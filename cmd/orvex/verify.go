package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/aieval"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/llm"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one JSON document")
	}
	return nil
}

type verifyError struct {
	code int
	error
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var v verifyError
	if errors.As(err, &v) {
		return v.code
	}
	return 1
}

// Accept flags before or after positional paths. A bare -generate keeps
// the original stdout contract. --generate FILE only emits suggestions.
func verifyArgs(args []string) []string {
	var flags, paths []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") {
			paths = append(paths, arg)
			continue
		}
		if arg == "--generate" && (len(paths) >= 3 || len(args)-i >= 5) && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			arg = "-suggest"
		}
		if strings.HasPrefix(arg, "--generate=") {
			arg = "-suggest=" + strings.TrimPrefix(arg, "--generate=")
		}
		flags = append(flags, arg)
		switch strings.TrimLeft(arg, "-") {
		case "suggest", "min-flow", "min-branch", "min-node", "before-dmn", "after-dmn", "junit", "answers":
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	return append(append(flags, "--"), paths...)
}
func verifyCLI(args []string) (result error) {
	defer func() {
		if result != nil {
			if _, ok := result.(verifyError); !ok {
				result = verifyError{2, result}
			}
		}
	}()

	f := flag.NewFlagSet("verify", flag.ContinueOnError)
	generate := f.Bool("generate", false, "write a suite expanded with integer boundary cases to stdout")
	html := f.Bool("html", false, "write self-contained HTML to stdout")
	junit := f.String("junit", "", "JUnit XML output file")
	suggest := f.String("suggest", "", "write reviewed proposals to a new file")
	summary := f.Bool("summary", false, "print text coverage and assertions")
	answers := f.String("answers", "", "JSON file of recorded model answers for evals")
	record := f.Bool("record", false, "ask the models of ORVEX_MODELS for missing answers and write them to -answers")
	branch := f.Float64("min-branch", 0, "required branch coverage percent")
	node := f.Float64("min-node", 0, "required node coverage percent")
	flow := f.Float64("min-flow", 0, "required flow coverage percent")
	var before, after []string
	f.Func("before-dmn", "baseline DMN (repeatable)", func(path string) error { before = append(before, path); return nil })
	f.Func("after-dmn", "candidate DMN (repeatable)", func(path string) error { after = append(after, path); return nil })
	if err := f.Parse(verifyArgs(args)); err != nil {
		return err
	}
	for _, n := range []float64{*branch, *node, *flow} {
		if n < 0 || n > 100 || math.IsNaN(n) {
			return fmt.Errorf("coverage limits must be 0..100")
		}
	}
	if f.NArg() < 3 || (*generate || *suggest != "") && (*html || *summary || *junit != "" || *branch+*node+*flow > 0) || *generate && *suggest != "" || *summary && *html {
		return fmt.Errorf("usage: orvex verify [-html | -summary | -generate | --generate FILE] [--min-branch N] [--min-node N] [--min-flow N] [-junit FILE] [-before-dmn FILE] [-after-dmn FILE] BEFORE AFTER SUITE.json [DECISIONS.dmn...]")
	}
	var report *verify.Report
	if *junit != "" {
		defer func() {
			if err := writeJUnit(*junit, report, result); err != nil {
				result = fmt.Errorf("JUnit: %w", err)
			}
		}()
	}
	args = f.Args()
	var req verify.Request
	for i, src := range []*verify.Source{&req.Before, &req.After} {
		data, err := os.ReadFile(args[i])
		if err != nil {
			return err
		}
		src.Source = string(data)
		src.Format = filepath.Ext(args[i])
	}
	var err error
	req.Before.Decisions, err = readDecisions(append(before, args[3:]...))
	if err != nil {
		return err
	}
	req.After.Decisions, err = readDecisions(append(after, args[3:]...))
	if err != nil {
		return err
	}
	file, err := os.Open(args[2])
	if err != nil {
		return err
	}
	defer file.Close()
	if err := decode(file, &req.Suite); err != nil {
		return err
	}
	if *suggest != "" {
		proposals, err := verify.Suggest(context.Background(), req)
		if err != nil {
			return err
		}
		data, err := json.MarshalIndent(proposals, "", "  ")
		if err != nil {
			return err
		}
		out, err := os.OpenFile(*suggest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = out.Write(append(data, '\n'))
		return errors.Join(err, out.Close())
	}
	if *generate {
		suite, err := verify.Generate(context.Background(), req)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(suite)
	}
	if *record && *answers == "" {
		return fmt.Errorf("-record needs -answers FILE")
	}
	r, err := verify.Compare(context.Background(), req)
	if err == nil {
		err = scoreEvals(&req, &r, *answers, *record)
	}
	if err != nil {
		if !*summary && !*html {
			_ = json.NewEncoder(os.Stdout).Encode(verify.Diagnose(err))
		}
		d := verify.Diagnose(err)
		return fmt.Errorf("%s [%s]: %w. %s", d.Status, d.Reason, err, d.Hint)
	}
	if reportStatus := r.Metrics; r.Violations == 0 && (reportStatus.Branch.Total > 0 && reportStatus.Branch.Percent < *branch || reportStatus.Node.Total > 0 && reportStatus.Node.Percent < *node || reportStatus.Flow.Total > 0 && reportStatus.Flow.Percent < *flow) {
		r.Status = verify.Fail
	}
	report = &r
	if *summary {
		fmt.Println(r.Status, r.Summary)
		for _, impact := range r.Impacts {
			if impact.Explanation != "" {
				fmt.Println(impact.Explanation, impact.Cases)
			}
		}
		for _, c := range r.Cases {
			for _, warning := range c.Before.Warnings {
				fmt.Println(c.ID, "before warning:", warning)
			}
			for _, warning := range c.After.Warnings {
				fmt.Println(c.ID, "after warning:", warning)
			}
			for _, a := range c.Asserts {
				fmt.Printf("%s %s %s = %s\n", c.ID, a.Version, a.Expr, a.Actual)
			}
			for _, v := range c.After.Missing {
				fmt.Printf("%s: %s\n", c.ID, v)
			}
		}
		for _, e := range r.Evals {
			before := "new"
			if e.Before != nil {
				before = fmt.Sprintf("%.3f", *e.Before)
			}
			fmt.Printf("eval %s (%s): %s -> %.3f\n", e.ID, e.Step, before, e.After)
			if e.Failure != "" {
				fmt.Printf("eval %s: %s\n", e.ID, e.Failure)
			}
			for _, c := range e.Cases {
				for _, note := range c.After.Notes {
					fmt.Printf("  %s: %s\n", c.ID, note)
				}
			}
		}
	} else if *html {
		body, e := renderReport("Verification report", r, nil)
		if e != nil {
			return e
		}
		if _, e = fmt.Fprint(os.Stdout, body); e != nil {
			return e
		}
	} else {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			return err
		}
	}
	if report.Violations > 0 {
		return verifyError{1, fmt.Errorf("%d cases violate policy, assertions or evaluation limits", report.Violations)}
	}
	for _, gate := range []struct {
		name string
		m    verify.Measure
		min  float64
	}{{"branch", r.Metrics.Branch, *branch}, {"node", r.Metrics.Node, *node}, {"flow", r.Metrics.Flow, *flow}} {
		if gate.m.Total > 0 && gate.m.Percent < gate.min {
			return verifyError{3, fmt.Errorf("%s coverage %.1f%% below %g%%", gate.name, gate.m.Percent, gate.min)}
		}
	}
	return nil
}

func verifyHTTP(c *gin.Context) {
	var req verify.Request
	if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &req); err != nil {
		c.JSON(400, verify.Diagnose(err))
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if c.Query("suggest") == "1" {
		v, err := verify.Suggest(ctx, req)
		respond(c, v, err)
		return
	}
	if c.Query("generate") == "1" {
		suite, err := verify.Generate(ctx, req)
		if err != nil {
			c.JSON(400, verify.Diagnose(err))
			return
		}
		c.JSON(200, suite)
		return
	}
	report, err := verify.Compare(ctx, req)
	if err == nil {
		// The server scores recorded answers only: it never spends tokens
		// for whoever may call this.
		err = aieval.Complete(ctx, &req, &report, nil)
	}
	if err != nil {
		c.JSON(400, verify.Diagnose(err))
		return
	}
	if c.Query("html") == "1" {
		html, err := renderReport("Verification report", report, nil)
		respond(c, gin.H{"Report": report, "HTML": html}, err)
		return
	}
	c.JSON(200, report)
}

// scoreEvals scores the evals of a suite with recorded answers. With
// record it asks the configured models for those missing, and keeps what
// they said even when a later one fails.
func scoreEvals(req *verify.Request, r *verify.Report, path string, record bool) error {
	if len(req.Suite.Evals) == 0 {
		return nil
	}
	known := map[string]string{}
	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &known)
		} else if record && errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		if err != nil {
			return fmt.Errorf("answers: %w", err)
		}
	}
	for k, v := range req.Suite.Answers {
		known[k] = v
	}
	req.Suite.Answers = known
	var model aieval.Model
	if record {
		g, err := llm.Load()
		if err != nil {
			return err
		}
		if g == nil {
			return errors.New("-record needs ORVEX_MODELS")
		}
		model = func(ctx context.Context, q llm.Request) (llm.Response, error) {
			return g.Chat(ctx, os.Getenv("ORVEX_TENANT"), q)
		}
	}
	before := len(known)
	err := aieval.Complete(context.Background(), req, r, model)
	if record && len(known) > before {
		data, e := json.MarshalIndent(known, "", "  ")
		if e == nil {
			e = os.WriteFile(path, append(data, '\n'), 0600)
		}
		err = errors.Join(err, e)
	}
	return err
}

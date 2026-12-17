package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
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

func verifyCLI(args []string) (result error) {
	f := flag.NewFlagSet("verify", flag.ContinueOnError)
	generate := f.Bool("generate", false, "write a suite expanded with integer boundary cases to stdout")
	html := f.Bool("html", false, "write self-contained HTML to stdout")
	junit := f.String("junit", "", "JUnit XML output file")
	var before, after []string
	f.Func("before-dmn", "baseline DMN (repeatable)", func(path string) error { before = append(before, path); return nil })
	f.Func("after-dmn", "candidate DMN (repeatable)", func(path string) error { after = append(after, path); return nil })
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() < 3 || (*generate && (*html || *junit != "")) {
		return fmt.Errorf("usage: orvex verify [-html | -generate] [-junit FILE] [-before-dmn FILE] [-after-dmn FILE] BEFORE AFTER SUITE.json [DECISIONS.dmn...]")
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
	if *generate {
		suite, err := verify.Generate(context.Background(), req)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(suite)
	}
	r, err := verify.Compare(context.Background(), req)
	if err != nil {
		return err
	}
	report = &r
	if *html {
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
		return fmt.Errorf("%d cases violate policy", report.Violations)
	}
	return nil
}

func verifyHTTP(c *gin.Context) {
	var req verify.Request
	if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &req); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	if c.Query("generate") == "1" {
		suite, err := verify.Generate(ctx, req)
		if err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, suite)
		return
	}
	report, err := verify.Compare(ctx, req)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if c.Query("html") == "1" {
		html, err := renderReport("Verification report", report, nil)
		respond(c, gin.H{"Report": report, "HTML": html}, err)
		return
	}
	c.JSON(200, report)
}

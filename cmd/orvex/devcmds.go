package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
)

// devClient talks to the engine that "orvex dev up" started.
type devClient struct {
	base string
	http http.Client
}

func newDevClient() (*devClient, error) {
	s, err := readDevState()
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fmt.Errorf("no engine is running: start it with `orvex dev up` in another terminal")
	}
	tenant := "dev"
	if cfg, err := devkit.Load("."); err == nil {
		tenant = cfg.Tenant
	}
	return &devClient{base: "http://" + s.Addr + "/api/v1/tenants/" + tenant, http: http.Client{Timeout: 30 * time.Second}}, nil
}

func (c *devClient) do(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var e struct{ Error string }
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("engine answered %s: %s", resp.Status, strings.TrimSpace(string(data)))
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// devInit prepares a project: the settings file and a flows folder. The flow
// itself is the developer's own BPMN, YAML or JSON file; -example copies one
// of the samples to start from.
func devInit(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("dev init", flag.ContinueOnError)
	example := flags.String("example", "", "also copy a sample flow into flows/: "+strings.Join(devkit.Flows(), ", "))
	yaml := flags.Bool("yaml", false, "with -example, the YAML version of the sample")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		return fmt.Errorf("usage: orvex dev init [-example NAME [-yaml]]")
	}
	files, err := devkit.Setup(".")
	if err != nil {
		return err
	}
	flow := "flows/YOUR_FLOW.bpmn"
	if *example != "" {
		var more []string
		if flow, more, err = devkit.Example(".", *example, *yaml); err != nil {
			return err
		}
		files = append(files, more...)
	}
	for _, f := range files {
		fmt.Fprintln(out, "wrote", f)
	}
	if *example == "" {
		fmt.Fprintln(out, "put your flow in flows/ (BPMN, YAML or JSON); each service task says what to run in an orvex.dev property")
	}
	fmt.Fprintf(out, "next: orvex dev up    (in another terminal, keep it open)\n      orvex dev run -f -var name=value %s\n", flow)
	return nil
}

// deployFile loads a flow file into the engine, unless its latest version
// already is this exact file, and returns the deployment to start.
func deployFile(c *devClient, path string) (engine.Deployment, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return engine.Deployment{}, err
	}
	def := engine.Definition{Format: filepath.Ext(path), Source: string(source)}
	plan, err := def.Check()
	if err != nil {
		return engine.Deployment{}, fmt.Errorf("%s: %w", path, err)
	}
	var versions []engine.Deployment
	if err := c.do("GET", "/definitions?process="+plan.Process, nil, &versions); err != nil {
		return engine.Deployment{}, err
	}
	if len(versions) > 0 {
		var latest engine.Definition
		if err := c.do("GET", fmt.Sprintf("/definitions/%d", versions[0].Version), nil, &latest); err == nil &&
			latest.Source == def.Source && latest.Format == def.Format {
			return versions[0], nil
		}
	}
	var dep engine.Deployment
	err = c.do("POST", "/definitions", def, &dep)
	return dep, err
}

func devImport(c *devClient, args []string, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: orvex dev import FLOW.{yaml,bpmn}")
	}
	source, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	var dep engine.Deployment
	err = c.do("POST", "/definitions", engine.Definition{Format: filepath.Ext(args[0]), Source: string(source)}, &dep)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "imported %s as version %d\n", dep.Process, dep.Version)
	return nil
}

type varFlags map[string]any

func (v varFlags) String() string { return "" }
func (v varFlags) Set(s string) error {
	k, val, ok := strings.Cut(s, "=")
	if !ok || k == "" {
		return fmt.Errorf("want name=value, got %q", s)
	}
	switch {
	case val == "true" || val == "false":
		v[k] = val == "true"
	case json.Unmarshal([]byte(val), new(int64)) == nil:
		var n int64
		json.Unmarshal([]byte(val), &n)
		v[k] = n
	default:
		v[k] = val
	}
	return nil
}

// runRecord is what a project remembers about a run it started.
type runRecord struct {
	ID, Process, Task string
	Started           time.Time
}

func runDir(id string) string { return filepath.Join(devkit.StateDir, "runs", id) }

func devRun(c *devClient, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("dev run", flag.ContinueOnError)
	task := flags.String("task", "", "what the agents should do; the flow variable `task`")
	follow := flags.Bool("f", false, "follow the run until it ends or needs you")
	vars := varFlags{}
	flags.Var(vars, "var", "a flow variable, name=value (repeatable)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("usage: orvex dev run [-task TEXT] [-var name=value] [-f] FLOW_FILE | PROCESS")
	}
	if *task != "" {
		vars["task"] = *task
	}
	target := flags.Arg(0)
	var dep engine.Deployment
	if info, err := os.Stat(target); err == nil && !info.IsDir() {
		// The file is the flow: load it when it changed, then run it.
		if dep, err = deployFile(c, target); err != nil {
			return err
		}
	} else {
		var versions []engine.Deployment
		if err := c.do("GET", "/definitions?process="+target, nil, &versions); err != nil {
			return err
		}
		if len(versions) == 0 {
			return fmt.Errorf("%s is neither a flow file nor a loaded process", target)
		}
		dep = versions[0]
	}
	process := dep.Process
	key := make([]byte, 6)
	rand.Read(key)
	var inst engine.Instance
	err := c.do("POST", "/instances", engine.StartRequest{Deployment: dep, BusinessKey: hex.EncodeToString(key), Variables: vars}, &inst)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(runDir(inst.ID), 0o700); err == nil {
		data, _ := json.Marshal(runRecord{ID: inst.ID, Process: process, Task: *task, Started: time.Now()})
		os.WriteFile(filepath.Join(runDir(inst.ID), "run.json"), data, 0o600)
	}
	fmt.Fprintf(out, "run %s started (%s v%d)\n", inst.ID, process, dep.Version)
	if !*follow {
		fmt.Fprintf(out, "follow it with: orvex dev status %s\n", inst.ID)
		return nil
	}
	return followRun(c, inst.ID, out)
}

// followRun prints each step of a run as it happens, until the run ends or waits
// for a person.
func followRun(c *devClient, id string, out io.Writer) error {
	printed := 0
	for {
		var hist []engine.Instance
		if err := c.do("GET", "/instances/"+id+"/history", nil, &hist); err != nil {
			return err
		}
		for ; printed < len(hist); printed++ {
			h := hist[printed]
			fmt.Fprintf(out, "  %s\n", describe(h))
		}
		var cur engine.Instance
		if err := c.do("GET", "/instances/"+id, nil, &cur); err != nil {
			return err
		}
		switch cur.Status {
		case "completed", "cancelled":
			fmt.Fprintf(out, "run %s %s\n", id, cur.Status)
			return nil
		case "incident":
			fmt.Fprintf(out, "run %s stopped on an incident: %s\nlogs: orvex dev logs %s\n", id, cur.Failure, id)
			return fmt.Errorf("run %s has an incident", id)
		}
		for _, w := range cur.Waits {
			if w.Status == "human" {
				fmt.Fprintf(out, "run %s waits for you at %s: orvex dev approve %s  (or reject)\n", id, w.Step, id)
				return nil
			}
		}
		if pending := pendingActions(c, id); len(pending) > 0 {
			a := pending[0]
			fmt.Fprintf(out, "the agent at %s asks to run %s\nrun %s waits for you: orvex dev approve %s  (or reject)\n", a.Step, describeAction(a), id, id)
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func describe(i engine.Instance) string {
	var steps []string
	for _, w := range i.Waits {
		s := w.Step + " (" + w.Status + ")"
		if w.Failure != "" {
			s += ": " + w.Failure
		}
		steps = append(steps, s)
	}
	if len(steps) == 0 {
		return i.Status
	}
	return "-> " + strings.Join(steps, ", ")
}

func devStatus(c *devClient, args []string, out io.Writer) error {
	if len(args) == 0 {
		entries, _ := os.ReadDir(filepath.Join(devkit.StateDir, "runs"))
		var runs []runRecord
		for _, e := range entries {
			var r runRecord
			if data, err := os.ReadFile(filepath.Join(runDir(e.Name()), "run.json")); err == nil && json.Unmarshal(data, &r) == nil {
				runs = append(runs, r)
			}
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].Started.After(runs[j].Started) })
		if len(runs) == 0 {
			fmt.Fprintln(out, "no runs yet: orvex dev run -f -task \"...\" PROCESS")
		}
		for _, r := range runs {
			state := "?"
			var cur engine.Instance
			if c.do("GET", "/instances/"+r.ID, nil, &cur) == nil {
				state = describe(cur)
				if len(cur.Waits) == 0 {
					state = cur.Status
				}
			}
			fmt.Fprintf(out, "%s  %-10s %s  %s\n", r.ID, r.Process, r.Started.Format("01-02 15:04"), state)
			if r.Task != "" {
				fmt.Fprintf(out, "    %s\n", clip(r.Task, 100))
			}
		}
		return nil
	}
	var cur engine.Instance
	if err := c.do("GET", "/instances/"+args[0], nil, &cur); err != nil {
		return err
	}
	fmt.Fprintf(out, "run %s  %s  %s\n", cur.ID, cur.Process, cur.Status)
	for _, w := range cur.Waits {
		line := fmt.Sprintf("  at %s (%s)", w.Step, w.Status)
		if w.Failure != "" {
			line += ": " + w.Failure
		}
		fmt.Fprintln(out, line)
	}
	for _, a := range pendingActions(c, cur.ID) {
		fmt.Fprintf(out, "  waits for you: %s at %s\n", describeAction(a), a.Step)
	}
	var budgets []engine.BudgetStatus
	if c.do("GET", "/instances/"+cur.ID+"/budget", nil, &budgets) == nil {
		for _, b := range budgets {
			line := fmt.Sprintf("  budget %s: %d tokens, %d tool calls, cost %.4f", b.Step, b.Used.Tokens, b.Used.ToolCalls, float64(b.Used.CostMicros)/1e6)
			if b.Exceeded != "" {
				line += "  EXCEEDED: " + b.Exceeded
			}
			fmt.Fprintln(out, line)
		}
	}
	if len(cur.Path) > 0 {
		fmt.Fprintf(out, "  path: %s\n", strings.Join(cur.Path, " > "))
	}
	keys := make([]string, 0, len(cur.Variables))
	for k := range cur.Variables {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(out, "  %s = %s\n", k, clip(fmt.Sprint(cur.Variables[k]), 100))
	}
	return nil
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

func devLogs(args []string, out io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("usage: orvex dev logs RUN [STEP]")
	}
	dir := runDir(args[0])
	if len(args) == 2 {
		data, err := os.ReadFile(devkit.LogPath(".", args[0], args[1]))
		if err != nil {
			return err
		}
		_, err = out.Write(data)
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("no logs for run %s here: %w", args[0], err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		fmt.Fprintf(out, "==== %s\n", strings.TrimSuffix(e.Name(), ".log"))
		data, _ := os.ReadFile(filepath.Join(dir, e.Name()))
		out.Write(data)
	}
	return nil
}

// pendingActions are the agent tool calls of a run that wait for a person.
func pendingActions(c *devClient, id string) []engine.Action {
	var all, pending []engine.Action
	if c.do("GET", "/instances/"+id+"/actions", nil, &all) != nil {
		return nil
	}
	for _, a := range all {
		if a.Status == engine.ActionPending {
			pending = append(pending, a)
		}
	}
	return pending
}

func describeAction(a engine.Action) string {
	return a.Tool + " " + clip(brief(a.Args), 120)
}

func brief(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// devDecide answers the person step of a run: approve is true to accept.
func devDecide(c *devClient, args []string, approve bool, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: orvex dev approve|reject RUN")
	}
	verb := "approved"
	if !approve {
		verb = "rejected"
	}
	// A tool call an agent asked for comes first: the agent is waiting on it.
	if pending := pendingActions(c, args[0]); len(pending) > 0 {
		a := pending[0]
		d := engine.ActionDecision{Approve: &approve, Reason: "from the terminal"}
		if err := c.do("POST", "/instances/"+args[0]+"/actions/"+a.Step+"/"+a.Key, d, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s %s at %s\n", verb, describeAction(a), a.Step)
		if len(pending) > 1 {
			fmt.Fprintf(out, "%d more call(s) wait for you\n", len(pending)-1)
		}
		return nil
	}
	var cur engine.Instance
	if err := c.do("GET", "/instances/"+args[0], nil, &cur); err != nil {
		return err
	}
	for _, w := range cur.Waits {
		if w.Status != "human" {
			continue
		}
		output := map[string]any{}
		for name, kind := range w.Form {
			if kind == "bool" {
				output[name] = approve
			}
		}
		if len(w.Form) == 0 && !approve {
			return fmt.Errorf("%s has no yes/no question: cancel the run with `orvex dev cancel %s` instead", w.Step, cur.ID)
		}
		cmd := engine.Command{Step: w.Step, Revision: w.Revision, Output: output}
		if err := c.do("POST", "/instances/"+args[0]+"/complete", cmd, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s %s\n", verb, w.Step)
		return nil
	}
	return fmt.Errorf("run %s is not waiting for you", args[0])
}

func devCancel(c *devClient, args []string, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: orvex dev cancel RUN")
	}
	var cur engine.Instance
	if err := c.do("GET", "/instances/"+args[0], nil, &cur); err != nil {
		return err
	}
	if err := c.do("POST", "/instances/"+args[0]+"/cancel", engine.Command{Revision: cur.Revision}, nil); err != nil {
		return err
	}
	fmt.Fprintln(out, "cancelled", args[0])
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/migration"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

func writeJSON(dir, name string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), append(data, '\n'), 0600)
}
func initCLI(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: orvex init NEW_DIRECTORY")
	}
	dir := args[0]
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	const source = `apiVersion: orvex/v1
kind: Workflow
metadata: {id: Purchase}
spec:
  variables: {amount: int, approved: bool}
  start: Review
  steps:
    Review: {type: human, next: Pay}
    Pay: {type: job, worker: payment, next: Done}
    Done: {type: end}
`
	if err := os.WriteFile(filepath.Join(dir, "process.yaml"), []byte(source), 0600); err != nil {
		return err
	}
	return writeJSON(dir, "suite.json", verify.Suite{Cases: []verify.Case{{ID: "purchase", Variables: map[string]any{"amount": 500}}}, Mocks: map[string]verify.Mock{"Review": {Output: map[string]any{"approved": true}}, "payment": {}}, Policies: []verify.Policy{{When: "amount > 0", Require: "Review"}}})
}

func runCLI(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("usage: orvex run PROCESS SUITE.json")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	src := verify.Source{Format: filepath.Ext(args[0]), Source: string(raw)}
	file, err := os.Open(args[1])
	if err != nil {
		return err
	}
	defer file.Close()
	var suite verify.Suite
	if err = decode(file, &suite); err != nil {
		return err
	}
	r, err := verify.Compare(context.Background(), verify.Request{Before: src, After: src, Suite: suite})
	if err != nil {
		return err
	}
	traces := map[string]verify.Trace{}
	for _, c := range r.Cases {
		traces[c.ID] = c.After
	}
	if err = json.NewEncoder(os.Stdout).Encode(traces); err != nil {
		return err
	}
	if r.Violations > 0 {
		return fmt.Errorf("%d policy violations", r.Violations)
	}
	return nil
}

// Migrate emits reviewable files, never a deployment. A fresh directory
// prevents a failed conversion from being confused with an older success.
func migrateCLI(args []string) error {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	raw := fs.String("types", "", "external declarations")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 2 {
		return fmt.Errorf("usage: orvex migrate [-types amount=int] FILE.bpmn NEW_DIRECTORY")
	}
	types, err := parseTypes(*raw)
	if err != nil {
		return err
	}
	xml, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return err
	}
	report, err := migration.Analyze(string(xml), types)
	if err != nil {
		return err
	}
	dir := fs.Arg(1)
	if err = os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err = writeJSON(dir, "review.json", report); err != nil {
		return err
	}
	if report.CompileError != "" || len(report.Processes) != 1 {
		return fmt.Errorf("conversion blocked, inspect review.json")
	}
	g, err := workflow.Parse(strings.NewReader(string(xml)), ".bpmn")
	if err != nil {
		return err
	}
	native, err := workflow.Native(g)
	if err != nil {
		return err
	}
	data, err := json.Marshal(native)
	if err != nil {
		return err
	}
	plan, err := (engine.Definition{Source: string(data), Format: ".json", Types: types}).Check()
	if err != nil {
		return err
	}
	suite := verify.Suite{Types: types, FailOnMappingChange: true, Cases: []verify.Case{{ID: "migration", Variables: map[string]any{}}}, Mocks: map[string]verify.Mock{}}
	for _, s := range plan.Steps {
		var key string
		switch s.Kind {
		case "serviceTask":
			key = s.Worker
		case "message":
			key = s.Message
		case "userTask":
			key = s.ID
		}
		if key != "" {
			suite.Mocks[key] = verify.Mock{Output: map[string]any{}}
		}
	}
	if err = writeJSON(dir, "suite.json", suite); err != nil {
		return err
	}
	if err = writeJSON(dir, "process.json", native); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Converted %s with %d review items. Supply real cases and mock outputs before deployment.\n", plan.Process, len(report.Findings))
	return nil
}

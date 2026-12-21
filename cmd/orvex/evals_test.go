package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyRecordsEvals(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		kind := "invoice"
		if strings.Contains(string(body), "Guess") {
			kind = "other"
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":"{\"kind\":\"%s\"}"}}]}`, kind)
	}))
	defer server.Close()
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	source := func(prompt string) string {
		return "apiVersion: orvex/v1\nkind: Workflow\nmetadata: {id: M}\nspec:\n  start: Read\n  variables: {mail: string, kind: string}\n  steps:\n    Read: {type: job, results: {kind: string}, ai: {prompt: \"" + prompt + " {{mail}}\"}, next: Done}\n    Done: {type: end}\n"
	}
	before, after := write("a.yaml", source("Classify")), write("b.yaml", source("Guess"))
	suite := write("s.json", `{"evals":[{"id":"kind","step":"Read","cases":[{"id":"1","input":{"mail":"pay"},"expect":{"kind":"invoice"}}]}]}`)
	answers := filepath.Join(dir, "answers.json")
	run := func(args ...string) (string, error) {
		old := os.Stdout
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = w
		err = verifyCLI(args)
		w.Close()
		os.Stdout = old
		out, _ := io.ReadAll(r)
		return string(out), err
	}
	if _, err := run(before, after, suite, "-summary"); exitCode(err) != 2 || !strings.Contains(err.Error(), "-record") {
		t.Fatal(err)
	}
	t.Setenv("ORVEX_MODELS", `{"models":[{"alias":"m","url":"`+server.URL+`"}]}`)
	if _, err := run(before, after, suite, "-summary", "-answers", answers, "-record"); exitCode(err) != 1 {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatal(calls)
	}
	// In CI the recorded answers do, without a model.
	server.Close()
	out, err := run(before, after, suite, "-summary", "-answers", answers, "-junit", filepath.Join(dir, "r.xml"))
	if exitCode(err) != 1 || !strings.Contains(out, "eval kind (Read): 1.000 -> 0.000") {
		t.Fatal(out, err)
	}
	if x, _ := os.ReadFile(filepath.Join(dir, "r.xml")); !strings.Contains(string(x), `name="eval kind"`) {
		t.Fatal(string(x))
	}
	if out, err = run(before, before, suite, "-html", "-answers", answers); err != nil || !strings.Contains(out, "AI evaluations") || !strings.Contains(out, "1.000") {
		t.Fatal(out, err)
	}
}

package main

import (
	"encoding/xml"
	"os"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

type testResult struct {
	Name    string `xml:"name,attr"`
	Class   string `xml:"classname,attr"`
	Failure string `xml:"failure,omitempty"`
	Error   string `xml:"error,omitempty"`
}
type testSuite struct {
	XMLName  xml.Name     `xml:"testsuite"`
	Name     string       `xml:"name,attr"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Cases    []testResult `xml:"testcase"`
}

func writeJUnit(path string, r *verify.Report, cause error) error {
	s := testSuite{Name: "Orvex Verify"}
	if r == nil {
		s.Errors = 1
		s.Cases = []testResult{{Name: "validation", Class: "Orvex", Error: cause.Error()}}
	} else {
		for _, c := range r.Cases {
			s.Cases = append(s.Cases, testResult{Name: c.ID, Class: "Orvex", Failure: strings.Join(c.After.Missing, "; ")})
		}
		for _, e := range r.Evals {
			s.Cases = append(s.Cases, testResult{Name: "eval " + e.ID, Class: "Orvex", Failure: e.Failure})
		}
		s.Failures = r.Violations
		if exitCode(cause) == 3 {
			s.Cases = append(s.Cases, testResult{Name: "coverage", Class: "Orvex", Failure: cause.Error()})
			s.Failures++
		}
	}
	s.Tests = len(s.Cases)
	b, err := xml.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0600)
}

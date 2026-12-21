package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"os"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/migration"
)

var page = template.Must(template.New("report").Funcs(template.FuncMap{
	"join": strings.Join,
	"score": func(v any) string {
		if p, ok := v.(*float64); ok {
			v = *p
		}
		return fmt.Sprintf("%.3f", v)
	},
	"pretty": func(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) },
}).Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<title>Orvex · {{.Title}}</title><style>
body{max-width:1040px;margin:4% auto;padding:0 24px;color:#172941;font:16px/1.5 system-ui;overflow-wrap:anywhere}header{color:#0759ba;font-weight:bold;letter-spacing:.15em}h1{margin:6px 0}table{border-collapse:collapse;width:100%}th,td,summary{padding:12px;text-align:left;border-bottom:1px solid #d6e1ed}th,pre{background:#f1f6fb}summary{cursor:pointer}pre{padding:14px;white-space:pre-wrap;overflow-wrap:anywhere}.bad{color:#ac2031}strong{color:#075b66}details{break-inside:avoid}small{color:#51637a}
</style><header>ORVEX</header><h1>{{.Title}}</h1>
{{with .Verify}}<p><b>{{.Status}}</b> · {{len .Cases}} cases · {{.Changed}} changed · {{.MappingChanges}} mapping changes · <b class="{{if .Violations}}bad{{end}}">{{.Violations}} violations</b></p>
<h2>Coverage</h2><pre>{{.Summary}}</pre><h2>Model differences</h2>{{range .Impacts}}{{if .Explanation}}<p>{{.Explanation}} {{join .Cases ", "}}</p>{{end}}{{end}}<pre>{{pretty .Differences}}</pre>
<small>{{.Scope}}</small>
{{range .Cases}}<details {{if or .Changed .After.Missing}}open{{end}}><summary><strong>{{.ID}}</strong> {{if .After.Missing}}<b class="bad">Missing {{join .After.Missing ", "}}</b>{{else if .Changed}}Changed{{else}}Unchanged{{end}} {{if .MappingChanged}}· mapping changed{{end}}</summary>
{{range .Before.Warnings}}<p>Before warning · {{.}}</p>{{end}}{{range .After.Warnings}}<p>After warning · {{.}}</p>{{end}}
{{range .Asserts}}<p>{{.Version}} · {{if .Pass}}PASS{{else}}<b class="bad">FAIL</b>{{end}} · <code>{{.Expr}}</code> · {{.Actual}}</p>{{end}}<p>Before · {{join .Before.Path " → "}}<br>After · {{join .After.Path " → "}}</p>
<details><summary>Variables, decisions and task payloads</summary><pre>{{pretty .}}</pre></details></details>{{end}}
{{if .Evals}}<h2>AI evaluations</h2><table><tr><th>Evaluation</th><th>Before</th><th>After</th><th>Result</th></tr>
{{range .Evals}}<tr><td>{{.ID}}<br><small>{{.Step}}</small></td><td>{{if .Before}}{{score .Before}}{{else}}new{{end}}</td><td>{{score .After}}</td><td>{{if .Failure}}<b class="bad">{{.Failure}}</b>{{else}}PASS{{end}}</td></tr>{{end}}</table>
{{range .Evals}}{{range .Cases}}{{if .After.Notes}}<p><strong>{{.ID}}</strong> · {{join .After.Notes "; "}}</p>{{end}}{{end}}{{end}}{{end}}
<h2>Untested routes</h2><pre>{{pretty .Untested}}</pre><h2>Static findings</h2><pre>{{pretty .Findings}}</pre>{{end}}
{{with .Migration}}<p>{{.Dialect}} · {{join .Processes ", "}}</p>
{{if .CompileError}}<p class="bad">Compilation blocked · {{.CompileError}}</p>{{else}}<strong>Compiled locally</strong>{{end}}
<p>Static inspection only. Confirm behavior on both engines before migrating.</p>
{{if .Nodes}}<h2>Node compatibility</h2>
<p>Supported means the model compiled and this node had no identified caveats. Needs review calls for an integration or behavior check. Needs change identifies a migration issue. Unverified means compilation stopped before support could be established.</p>
<table><tr><th>Line</th><th>Node</th><th>Status</th><th>Action</th></tr>
{{range .Nodes}}<tr><td>{{.Line}}</td><td>{{.ID}}{{if .Name}} · {{.Name}}{{end}}<br><small>{{.Kind}}</small></td><td>{{.Status}}</td>
<td>{{range .Notes}}<p><strong>{{.Feature}}</strong> (line {{.Line}})<br>{{.Action}}</p>{{end}}</td></tr>{{end}}</table>{{end}}
<h2>Feature inventory and review notes</h2>
<table><tr><th>Line</th><th>Element</th><th>Feature</th><th>Review action</th></tr>{{range .Findings}}<tr><td>{{.Line}}</td><td>{{.Node}}</td><td>{{.Feature}}</td><td>{{.Action}}</td></tr>{{end}}</table>
<h2>Element inventory</h2><pre>{{pretty .Inventory}}</pre>{{end}}</html>`))

func renderReport(title string, verify, analysis any) (string, error) {
	var buf bytes.Buffer
	err := page.Execute(&buf, map[string]any{"Title": title, "Verify": verify, "Migration": analysis})
	return buf.String(), err
}

type analysisRequest struct {
	Source string
	Types  map[string]string
}
type analysisResponse struct {
	migration.Report
	HTML string
}

func analyzeCLI(args []string) error {
	f := flag.NewFlagSet("analyze", flag.ContinueOnError)
	html := f.Bool("html", false, "write self-contained HTML to stdout")
	raw := f.String("types", "", "external variable declarations")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 1 {
		return fmt.Errorf("usage: orvex analyze [-html] [-types amount=int] FILE.bpmn")
	}
	types, err := parseTypes(*raw)
	if err != nil {
		return err
	}
	src, err := os.ReadFile(f.Arg(0))
	if err != nil {
		return err
	}
	r, err := migration.Analyze(string(src), types)
	if err != nil {
		return err
	}
	if *html {
		body, e := renderReport("Migration review", nil, r)
		if e != nil {
			return e
		}
		_, err = fmt.Fprint(os.Stdout, body)
	} else {
		err = json.NewEncoder(os.Stdout).Encode(r)
	}
	if err != nil {
		return err
	}
	if r.CompileError != "" {
		return fmt.Errorf("compilation blocked: %s", r.CompileError)
	}
	return nil
}

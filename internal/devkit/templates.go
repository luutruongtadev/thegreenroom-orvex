package devkit

import (
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed templates/*
var templates embed.FS

// Flows lists the flows that Init can write.
func Flows() []string {
	entries, _ := templates.ReadDir("templates")
	seen := map[string]bool{}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if n == ConfigFile || strings.HasSuffix(n, ".dev.yaml") {
			continue
		}
		if name := strings.TrimSuffix(n, filepath.Ext(n)); !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// Init writes a flow and what it needs into dir, and returns the files it
// wrote. The flow is a BPMN file with its commands drawn in, or with yaml set
// a YAML flow with its commands in flows/<flow>.dev.yaml. It never overwrites
// a file.
func Init(dir, flow string, yaml bool) ([]string, error) {
	config, _ := templates.ReadFile("templates/" + ConfigFile)
	type file struct {
		path string
		data []byte
		// shared files may exist already: several flows use them
		shared bool
	}
	var files []file
	if yaml {
		body, err := templates.ReadFile("templates/" + flow + ".yaml")
		if err != nil {
			return nil, fmt.Errorf("unknown flow %q (have: %s)", flow, strings.Join(Flows(), ", "))
		}
		steps, _ := templates.ReadFile("templates/" + flow + ".dev.yaml")
		files = append(files, file{path: filepath.Join(dir, "flows", flow+".yaml"), data: body},
			file{path: filepath.Join(dir, "flows", flow+".dev.yaml"), data: steps})
	} else {
		body, err := templates.ReadFile("templates/" + flow + ".bpmn")
		if err != nil {
			return nil, fmt.Errorf("unknown flow %q (have: %s)", flow, strings.Join(Flows(), ", "))
		}
		files = append(files, file{path: filepath.Join(dir, "flows", flow+".bpmn"), data: body})
	}
	files = append(files, file{path: filepath.Join(dir, ConfigFile), data: config, shared: true})
	var write []file
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			if f.shared {
				continue
			}
			return nil, fmt.Errorf("%s already exists", f.path)
		}
		write = append(write, f)
	}
	var written []string
	for _, f := range write {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return written, err
		}
		if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
			return written, err
		}
		written = append(written, f.path)
	}
	return written, nil
}

// RunHint is an example "orvex dev run" command for a flow.
func RunHint(flow string) string {
	if flow == "parallel" {
		return `orvex dev run -f -var feature="add --version" -var fix="fix the empty-input crash" -var tests="cover the parser" Parallel`
	}
	return `orvex dev run -f -task "add a --version flag" Solo`
}

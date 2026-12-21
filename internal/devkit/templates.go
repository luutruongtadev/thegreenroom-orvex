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

// Setup prepares dir for the kit: orvex.dev.yaml, unless there is one, and a
// flows folder for the developer's own flow files. It returns what it wrote.
func Setup(dir string) ([]string, error) {
	if err := os.MkdirAll(filepath.Join(dir, "flows"), 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ConfigFile)
	if _, err := os.Stat(path); err == nil {
		return nil, nil
	}
	config, _ := templates.ReadFile("templates/" + ConfigFile)
	if err := os.WriteFile(path, config, 0o644); err != nil {
		return nil, err
	}
	return []string{path}, nil
}

// Example copies a sample flow into dir/flows: a BPMN file with its commands
// drawn in, or with yaml set a YAML flow and its flows/<flow>.dev.yaml. It
// returns the flow file and every file written, and never overwrites one.
func Example(dir, flow string, yaml bool) (string, []string, error) {
	type file struct {
		path string
		data []byte
	}
	var files []file
	if yaml {
		body, err := templates.ReadFile("templates/" + flow + ".yaml")
		if err != nil {
			return "", nil, fmt.Errorf("unknown example %q (have: %s)", flow, strings.Join(Flows(), ", "))
		}
		steps, _ := templates.ReadFile("templates/" + flow + ".dev.yaml")
		files = []file{{filepath.Join(dir, "flows", flow+".yaml"), body}, {filepath.Join(dir, "flows", flow+".dev.yaml"), steps}}
	} else {
		body, err := templates.ReadFile("templates/" + flow + ".bpmn")
		if err != nil {
			return "", nil, fmt.Errorf("unknown example %q (have: %s)", flow, strings.Join(Flows(), ", "))
		}
		files = []file{{filepath.Join(dir, "flows", flow+".bpmn"), body}}
	}
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			return "", nil, fmt.Errorf("%s already exists", f.path)
		}
	}
	var written []string
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
			return "", written, err
		}
		if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
			return "", written, err
		}
		written = append(written, f.path)
	}
	return files[0].path, written, nil
}

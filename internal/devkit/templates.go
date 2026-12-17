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
	var names []string
	for _, e := range entries {
		if n := e.Name(); n != ConfigFile && !strings.HasSuffix(n, ".dev.yaml") {
			names = append(names, strings.TrimSuffix(n, filepath.Ext(n)))
		}
	}
	sort.Strings(names)
	return names
}

// Init writes a flow and the configuration for it into dir, and returns the
// files it wrote. It never overwrites a file.
func Init(dir, flow string) ([]string, error) {
	body, err := templates.ReadFile("templates/" + flow + ".yaml")
	if err != nil {
		return nil, fmt.Errorf("unknown flow %q (have: %s)", flow, strings.Join(Flows(), ", "))
	}
	steps, _ := templates.ReadFile("templates/" + flow + ".dev.yaml")
	config, _ := templates.ReadFile("templates/" + ConfigFile)
	files := []struct {
		path string
		data []byte
	}{
		{filepath.Join(dir, "flows", flow+".yaml"), body},
		{filepath.Join(dir, "flows", flow+".dev.yaml"), steps},
		{filepath.Join(dir, ConfigFile), config},
	}
	for i, f := range files {
		if _, err := os.Stat(f.path); err == nil {
			if i == 2 { // the settings may be shared by several flows
				files = files[:2]
				break
			}
			return nil, fmt.Errorf("%s already exists", f.path)
		}
	}
	var written []string
	for _, f := range files {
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

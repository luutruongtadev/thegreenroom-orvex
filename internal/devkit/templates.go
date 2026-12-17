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
		if n := e.Name(); n != ConfigFile {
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
	config, _ := templates.ReadFile("templates/" + ConfigFile)
	files := []struct {
		path string
		data []byte
	}{
		{filepath.Join(dir, "flows", flow+".yaml"), body},
		{filepath.Join(dir, ConfigFile), config},
	}
	for _, f := range files {
		if _, err := os.Stat(f.path); err == nil {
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

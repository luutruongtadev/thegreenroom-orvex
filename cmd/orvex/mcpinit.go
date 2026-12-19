package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/plugin/examples"
)

func (d *devMCP) initFlow(template string) (any, error) {
	var file string
	switch template {
	case "delivery", "consensus", "hotfix", "parallel", "autonomous", "feature", "fix", "team-review", "release":
		file = template + ".bpmn"
	case "solo", "bugfix", "review", "custom":
		file = template + ".yaml"
	default:
		return nil, errors.New("choose delivery, hotfix, consensus, feature, fix, team-review, release, solo, parallel, autonomous, bugfix, review or custom")
	}
	content, err := examples.Files.ReadFile(file)
	if err != nil {
		return nil, err
	}
	check := ""
	if template == "hotfix" || template == "autonomous" || template == "feature" || template == "fix" {
		if check, err = projectCheck(d.root); err != nil {
			return nil, err
		}
		content = bytes.Replace(content, []byte(`"until": "go test ./..."`), []byte(`"until": "`+check+`"`), 1)
	}
	def := engine.Definition{Format: filepath.Ext(file), Source: string(content)}
	if _, err := def.Check(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(d.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if err = root.Mkdir("flows", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err := root.Lstat("flows")
	if err != nil || !info.IsDir() {
		return nil, errors.New("flows must be a directory inside this project, not a symlink")
	}
	path := filepath.Join("flows", file)
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	created := err == nil
	if errors.Is(err, os.ErrExist) {
		info, e := root.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Size() != int64(len(content)) {
			return nil, fmt.Errorf("%s exists, left unchanged", path)
		}
		existing, e := os.ReadFile(filepath.Join(d.root, path))
		if e != nil || !bytes.Equal(existing, content) {
			return nil, fmt.Errorf("%s differs, left unchanged", path)
		}
	} else if err != nil {
		return nil, err
	} else {
		_, err = f.Write(content)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return nil, err
		}
	}
	result := object{"file": path, "created": created, "next": "review and commit the template before /orvex:run " + path}
	if check != "" {
		result["check"] = check
	}
	if _, err := devkit.Head(d.root); err != nil {
		result["warning"] = "Initialize Git and make a first commit before using worktrees."
	}
	return result, nil
}

// projectCheck picks the test command for the Check step of the autonomous
// template from the build files at the project root. It reads only regular
// files inside the project and falls back to go test ./....
func projectCheck(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	has := func(name string) bool {
		info, err := root.Lstat(name)
		return err == nil && info.Mode().IsRegular()
	}
	switch {
	case has("mvnw"):
		return "./mvnw -q test", nil
	case has("pom.xml"):
		return "mvn -q test", nil
	case has("gradlew"):
		return "./gradlew test", nil
	case has("build.gradle") || has("build.gradle.kts"):
		return "gradle test", nil
	case has("package.json") && npmTest(root):
		return "npm test", nil
	case has("go.mod"):
		return "go test ./...", nil
	case has("pyproject.toml") || has("pytest.ini"):
		return "pytest -q", nil
	}
	return "go test ./...", nil
}

// npmTest reports whether package.json defines a test script other than the
// placeholder npm init writes.
func npmTest(root *os.Root) bool {
	f, err := root.Open("package.json")
	if err != nil {
		return false
	}
	defer f.Close()
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&pkg) != nil {
		return false
	}
	test := pkg.Scripts["test"]
	return test != "" && !strings.Contains(test, "no test specified")
}

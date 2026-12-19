package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPluginInit(t *testing.T) {
	d := &devMCP{root: t.TempDir()}
	for _, name := range []string{"delivery", "hotfix", "consensus", "feature", "fix", "team-review", "release", "parallel", "autonomous", "solo", "review", "bugfix", "custom"} {
		for _, created := range []bool{true, false} {
			v, err := d.flow(context.Background(), "orvex_init", []byte(`{"template":"`+name+`"}`), sessionIdentity{})
			if err != nil || v.(object)["created"] != created {
				t.Fatal(name, v, err)
			}
		}
	}
	p := filepath.Join(d.root, "flows", "parallel.bpmn")
	if err := os.WriteFile(p, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.initFlow("parallel"); err == nil {
		t.Fatal("expected conflict")
	}
	if data, _ := os.ReadFile(p); string(data) != "mine" {
		t.Fatal("overwritten")
	}
	if _, err := d.initFlow("../x"); err == nil {
		t.Fatal("accepted invalid template")
	}
	d.root = t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(d.root, "flows")); err != nil {
		t.Fatal(err)
	}
	if _, err := d.initFlow("solo"); err == nil {
		t.Fatal("followed symlink")
	}
}

func TestPluginInitCheck(t *testing.T) {
	for _, c := range []struct {
		files map[string]string
		check string
	}{
		{nil, "go test ./..."},
		{map[string]string{"mvnw": "", "pom.xml": ""}, "./mvnw -q test"},
		{map[string]string{"pom.xml": ""}, "mvn -q test"},
		{map[string]string{"gradlew": "", "build.gradle": ""}, "./gradlew test"},
		{map[string]string{"build.gradle.kts": ""}, "gradle test"},
		{map[string]string{"package.json": `{"scripts":{"test":"vitest run"}}`}, "npm test"},
		{map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`, "go.mod": ""}, "go test ./..."},
		{map[string]string{"pyproject.toml": ""}, "pytest -q"},
	} {
		d := &devMCP{root: t.TempDir()}
		for name, data := range c.files {
			if err := os.WriteFile(filepath.Join(d.root, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		v, err := d.initFlow("autonomous")
		if err != nil || v.(object)["check"] != c.check {
			t.Fatal(c.files, v, err)
		}
		data, _ := os.ReadFile(filepath.Join(d.root, "flows", "autonomous.bpmn"))
		if !strings.Contains(string(data), `"until": "`+c.check+`"`) {
			t.Fatal(c.check, "not in flow")
		}
		if v, err = d.initFlow("autonomous"); err != nil || v.(object)["created"] != false {
			t.Fatal("rerun", v, err)
		}
	}
	d := &devMCP{root: t.TempDir()}
	if err := os.Mkdir(filepath.Join(d.root, "mvnw"), 0700); err != nil {
		t.Fatal(err)
	}
	if v, err := d.initFlow("autonomous"); err != nil || v.(object)["check"] != "go test ./..." {
		t.Fatal("directory taken for mvnw", v, err)
	}
}

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPluginInit(t *testing.T) {
	d := &devMCP{root: t.TempDir()}
	for _, name := range []string{"parallel", "autonomous", "solo", "review", "bugfix", "custom"} {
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

package engine

import (
	"os"
	"testing"
)

func BenchmarkDeploymentProgram(b *testing.B) {
	raw, err := os.ReadFile("../examples/verify/before.yaml")
	if err != nil {
		b.Fatal(err)
	}
	d := Definition{Format: ".yaml", Source: string(raw), Types: map[string]string{"amount": "int"}}
	b.ReportAllocs()
	for n := 0; n < b.N; n++ {
		if _, err := d.program(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCachedProgram(b *testing.B) {
	raw, err := os.ReadFile("../examples/verify/before.yaml")
	if err != nil {
		b.Fatal(err)
	}
	d := Definition{Format: ".yaml", Source: string(raw), Types: map[string]string{"amount": "int"}}
	var cache programCache
	b.ReportAllocs()
	for n := 0; n < b.N; n++ {
		if _, err := cache.get(d); err != nil {
			b.Fatal(err)
		}
	}
}
func TestCachedProgram(t *testing.T) {
	raw, err := os.ReadFile("../examples/verify/before.yaml")
	if err != nil {
		t.Fatal(err)
	}
	d := Definition{Format: ".yaml", Source: string(raw), Types: map[string]string{"amount": "int"}}
	var cache programCache
	for n := 0; n < 12; n++ {
		t.Run("parallel", func(t *testing.T) {
			t.Parallel()
			for j := 0; j < 10; j++ {
				p, err := cache.get(d)
				if err != nil || p.Process() != "Order" {
					t.Fatal(err)
				}
				invalid := d
				invalid.Types = map[string]string{"amount": "invalid"}
				if _, err := cache.get(invalid); err == nil {
					t.Fatal("stale program")
				}
			}
		})
	}
}

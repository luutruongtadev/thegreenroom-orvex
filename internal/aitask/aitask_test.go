package aitask

import (
	"reflect"
	"strings"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/ir"
)

func TestRender(t *testing.T) {
	got, err := Render("{{a.b}} and {{ list }}: {{n}}", map[string]any{"a": map[string]any{"b": "{{n}}"}, "list": []any{int64(1), "x"}, "n": int64(3)})
	if err != nil || got != `{{n}} and [1,"x"]: 3` {
		t.Fatal(got, err)
	}
	if _, err := Render("{{missing}}", nil); err == nil {
		t.Fatal("rendered a hole")
	}
	if _, err := Paths("{{a b}}"); err == nil {
		t.Fatal("accepted a bad path")
	}
}

func TestParse(t *testing.T) {
	results := map[string]string{"kind": "string", "n": "int", "ok": "bool", "tags": "array"}
	low := int64(1)
	fields := map[string]ir.AIField{"kind": {Enum: []any{"a", "b"}}, "n": {Min: &low}}
	got, err := Parse("```json\n{\"kind\":\"a\",\"n\":2.0,\"ok\":true,\"tags\":[1]}\n```", results, fields)
	if err != nil || !reflect.DeepEqual(got, map[string]any{"kind": "a", "n": int64(2), "ok": true, "tags": []any{int64(1)}}) {
		t.Fatal(got, err)
	}
	for text, want := range map[string]string{
		`hello`: "not one JSON object",
		`{"kind":"a","n":2,"ok":true,"tags":[]} thanks`: "text after",
		`{"kind":"c","n":2,"ok":true,"tags":[]}`:        "must be one of",
		`{"kind":"a","n":0,"ok":true,"tags":[]}`:        "out of range",
		`{"kind":"a","n":1.5,"ok":true,"tags":[]}`:      "must be a integer",
		`{"kind":"a","n":2,"ok":"yes","tags":[]}`:       "must be a boolean",
		`{"kind":"a","n":2,"ok":true}`:                  `missing field "tags"`,
		`{"kind":"a","n":2,"ok":true,"tags":[],"x":1}`:  "unexpected field",
	} {
		if _, err := Parse(text, results, fields); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	if _, strict := Schema(results, fields); strict {
		t.Fatal("an untyped array cannot be strict")
	}
}

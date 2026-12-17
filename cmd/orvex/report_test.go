package main

import (
	"strings"
	"testing"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/migration"
)

func TestHTMLEscapesModel(t *testing.T) {
	page, err := renderReport("Review", nil, migration.Report{CompileError: "<script>alert(1)</script>"})
	if err != nil || strings.Contains(page, "<script>") || !strings.Contains(page, "&lt;script&gt;") {
		t.Fatal(err)
	}
}

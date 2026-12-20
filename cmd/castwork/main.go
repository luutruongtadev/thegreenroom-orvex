// Command castwork is Castwork on its own: code mode over MCP tools in a
// local sandbox, with a log, rules, approvals and snippets. The same
// commands run as orvex cast. See docs/castwork.md.
package main

import (
	"fmt"
	"os"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/castcli"
)

// buildVersion is set at build time: -ldflags "-X main.buildVersion=1.2.0".
var buildVersion = "dev"

func main() {
	args := os.Args[1:]
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Println("castwork " + buildVersion)
		return
	}
	p := castcli.Program{Name: "castwork", MCP: []string{"mcp"}, Version: buildVersion}
	if err := castcli.Run(p, args, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "castwork:", err)
		os.Exit(1)
	}
}

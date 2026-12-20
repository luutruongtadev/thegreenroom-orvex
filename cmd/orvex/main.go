package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/castcli"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(exitCode(err))
	}
}

// buildVersion is set at build time: -ldflags "-X main.buildVersion=0.1.4".
var buildVersion = "dev"

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "bench":
			return benchmarkCLI(args[1:])
		case "version", "--version":
			fmt.Println("orvex " + buildVersion)
			return nil
		case "mcp":
			if len(args) > 1 {
				if args[1] != "--dev" || len(args) > 3 || (len(args) == 3 && args[2] != "--claude") {
					return fmt.Errorf("usage: orvex mcp [--dev [--claude]]")
				}
				return serveDevMCP(os.Stdin, os.Stdout, len(args) == 3)
			}
			return serveMCP(os.Stdin, os.Stdout)
		case "init":
			return initCLI(args[1:])
		case "run":
			return runCLI(args[1:])
		case "migrate":
			return migrateCLI(args[1:])
		case "dev":
			return devKit(args[1:], os.Stdout)
		case "cast":
			return castcli.Run(castcli.Program{Name: "orvex cast", MCP: []string{"cast", "mcp"}, Version: buildVersion}, args[1:], os.Stdin, os.Stdout)
		}
	}
	if len(args) == 1 && args[0] == "engine" {
		return serveEngine()
	}
	if len(args) > 0 && args[0] == "analyze" {
		return analyzeCLI(args[1:])
	}
	if len(args) > 0 && args[0] == "verify" {
		return verifyCLI(args[1:])
	}
	if len(args) == 1 && (args[0] == "studio" || args[0] == "modeler") {
		return studio()
	}
	if len(args) == 0 || (args[0] != "validate" && args[0] != "simulate") {
		return fmt.Errorf("usage: orvex mcp | orvex cast <init|mcp|run|log|show> | orvex init DIR | orvex run PROCESS SUITE | orvex migrate FILE.bpmn DIR | orvex engine | orvex dev | orvex analyze [-html] FILE.bpmn | orvex verify [-html | -generate] [-junit FILE] [-before-dmn FILE] [-after-dmn FILE] BEFORE AFTER SUITE.json | orvex modeler | orvex <validate|simulate> [-types name=type,...] FILE.{bpmn,yaml,json}")
	}
	return check(args[0], args[1:])
}

// check compiles a file with the rules the engine applies on deploy:
// conditions, timers, messages, mappings, workers and retries.
func check(command string, args []string) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	declared := flags.String("types", "", "variable types not declared in the file, such as amount=int,ok=bool")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() < 1 {
		return fmt.Errorf("usage: orvex %s [-types name=type,...] FILE.{bpmn,yaml,json} [DECISIONS.dmn...]", command)
	}
	decisions, err := readDecisions(flags.Args()[1:])
	if err != nil {
		return err
	}
	types, err := parseTypes(*declared)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(flags.Arg(0))
	if err != nil {
		return err
	}
	plan, err := engine.Definition{Format: filepath.Ext(flags.Arg(0)), Source: string(source), Types: types, Decisions: decisions}.Check()
	if err != nil {
		return hint(err)
	}
	if command == "validate" {
		fmt.Printf("%s: valid (%d steps)\n", plan.Process, len(plan.Steps))
		return nil
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(plan)
}

// parseTypes reads name=type pairs separated by commas.
func parseTypes(s string) (map[string]string, error) {
	types := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		name, kind, ok := strings.Cut(pair, "=")
		name, kind = strings.TrimSpace(name), strings.TrimSpace(kind)
		if !ok || name == "" || kind == "" {
			return nil, fmt.Errorf("invalid type %q: use name=type", pair)
		}
		if !verify.Type(kind) {
			return nil, fmt.Errorf("%s: unknown type %q, use string, int, bool, object or array", name, kind)
		}
		if types[name] != "" {
			return nil, fmt.Errorf("duplicate type %s", name)
		}
		types[name] = kind
	}
	return types, nil
}

func hint(err error) error {
	if strings.Contains(err.Error(), "undeclared reference") {
		return fmt.Errorf("%w\ndeclare the variable under spec.variables, or pass -types name=type", err)
	}
	return err
}

func studio() error {
	router := gin.New()
	router.Use(gin.Recovery())
	assets(router)
	router.GET("/api/v1/tenants", func(c *gin.Context) {
		c.JSON(200, gin.H{"Tenants": []gin.H{{"ID": "offline", "Name": "Local Modeler", "Offline": true}}})
	})
	local := router.Group("/api/v1/tenants/offline", func(c *gin.Context) { c.Set("roles", []string{"designer"}) })
	modelerAPI(local, nil)
	router.POST("/api/v1/preview", preview)
	router.POST("/api/v1/verify", verifyHTTP)
	server := http.Server{Addr: "127.0.0.1:8788", Handler: router, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	fmt.Println("Orvex Modeler http://" + server.Addr + "/modeler")
	return server.ListenAndServe()
}

// preview returns the execution plan of a raw file. Pass variable types the
// file does not declare as ?types=amount=int,ok=bool.
func preview(c *gin.Context) {
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	types, err := parseTypes(c.Query("types"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	plan, err := engine.Definition{Format: c.ContentType(), Source: string(body), Types: types}.Check()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, plan)
}

// readDecisions loads the DMN files a workflow calls.
func readDecisions(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		if !strings.EqualFold(filepath.Ext(p), ".dmn") {
			return nil, fmt.Errorf("%s: expected a .dmn decision file", p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		out = append(out, string(data))
	}
	return out, nil
}

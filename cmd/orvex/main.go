package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == "engine" {
		return serveEngine()
	}
	if len(args) == 4 && args[0] == "verify" {
		return verifyCLI(args[1:])
	}
	if len(args) == 1 && args[0] == "studio" {
		return studio()
	}
	if len(args) != 2 || (args[0] != "validate" && args[0] != "simulate") {
		return fmt.Errorf("usage: orvex engine | orvex verify BEFORE AFTER SUITE.json | orvex studio | orvex <validate|simulate> FILE.{bpmn,yaml,json}")
	}
	file, err := os.Open(args[1])
	if err != nil {
		return err
	}
	defer file.Close()
	plan, err := workflow.Compile(file, filepath.Ext(args[1]))
	if err != nil {
		return err
	}
	if args[0] == "validate" {
		fmt.Printf("%s: preview supported (%d steps)\n", plan.Process, len(plan.Steps))
		return nil
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(plan)
}

func studio() error {
	const dist = "node_modules/bpmn-js/dist"
	for _, path := range []string{dist + "/bpmn-modeler.production.min.js", "studio/index.html"} {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("run npm ci and start from repository root: %w", err)
		}
	}
	router := gin.New()
	router.Use(gin.Recovery())
	router.Static("/vendor", dist)
	router.StaticFile("/", "studio/index.html")
	router.StaticFile("/app.js", "studio/app.js")
	router.StaticFile("/example.bpmn", "examples/payment.bpmn")
	router.POST("/api/v1/preview", preview)
	router.POST("/api/v1/verify", verifyHTTP)
	server := http.Server{Addr: "127.0.0.1:8787", Handler: router, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	fmt.Println("Orvex Studio http://" + server.Addr)
	return server.ListenAndServe()
}

func preview(c *gin.Context) {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	plan, err := workflow.Compile(body, c.ContentType())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, plan)
}

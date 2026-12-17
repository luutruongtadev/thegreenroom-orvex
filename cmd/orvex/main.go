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
	if len(args) == 1 && (args[0] == "studio" || args[0] == "modeler") {
		return studio()
	}
	if len(args) != 2 || (args[0] != "validate" && args[0] != "simulate") {
		return fmt.Errorf("usage: orvex engine | orvex verify BEFORE AFTER SUITE.json | orvex modeler | orvex <validate|simulate> FILE.{bpmn,yaml,json}")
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

func preview(c *gin.Context) {
	body := http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20)
	plan, err := workflow.Compile(body, c.ContentType())
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, plan)
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

func decode(r io.Reader, dst any) error {
	d := json.NewDecoder(r)
	d.UseNumber()
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one JSON document")
	}
	return nil
}

func verifyCLI(args []string) error {
	var req verify.Request
	for i, src := range []*verify.Source{&req.Before, &req.After} {
		data, err := os.ReadFile(args[i])
		if err != nil {
			return err
		}
		src.Source = string(data)
		src.Format = filepath.Ext(args[i])
	}
	decisions, err := readDecisions(args[3:])
	if err != nil {
		return err
	}
	req.Before.Decisions, req.After.Decisions = decisions, decisions
	file, err := os.Open(args[2])
	if err != nil {
		return err
	}
	defer file.Close()
	if err := decode(file, &req.Suite); err != nil {
		return err
	}
	report, err := verify.Compare(context.Background(), req)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return err
	}
	if report.Violations > 0 {
		return fmt.Errorf("%d cases violate policy", report.Violations)
	}
	return nil
}

func verifyHTTP(c *gin.Context) {
	var req verify.Request
	if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &req); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	report, err := verify.Compare(ctx, req)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, report)
}

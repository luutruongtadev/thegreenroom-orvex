package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/orvexhome"
)

// Files the session hook leaves for MCP calls. Shared with Castwork's
// build for Node, so keep this file free of engine and Dev Kit imports.

func digest(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func hookPath(name string) (string, error) {
	h, err := orvexhome.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, "sessions", name), nil
}
func saveHookFile(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

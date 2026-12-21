//go:build !js

package main

import (
	"os"
	"path/filepath"
)

// castCommand is how a client starts this program: the orvex binary.
func castCommand() ([]string, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return []string{exe}, nil
}

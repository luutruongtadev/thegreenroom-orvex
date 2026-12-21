// Package orvexhome finds Orvex's directory for local state.
package orvexhome

import (
	"os"
	"path/filepath"
)

// Home is ORVEX_HOME, or .orvex in the user's home directory.
func Home() (string, error) {
	if h := os.Getenv("ORVEX_HOME"); h != "" {
		return h, nil
	}
	u, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(u, ".orvex"), nil
}

//go:build !windows

package devstore

// holdChildren is needed on Windows only: elsewhere a stopped orvex gets a
// signal and stops the database itself.
func holdChildren() error { return nil }

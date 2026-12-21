//go:build !windows

package main

import "syscall"

// alive reports whether a process with this id is running.
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

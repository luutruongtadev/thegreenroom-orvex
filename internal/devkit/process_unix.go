//go:build !windows

package devkit

import (
	"os/exec"
	"syscall"
)

// shellCommand runs a flow's run or until line with the POSIX shell.
func shellCommand(command string) *exec.Cmd { return exec.Command("sh", "-c", command) }

// ShellName describes the shell that runs run and until lines.
func ShellName() string { return "sh -c" }

// group holds a command and everything it starts, so that a timeout stops
// them all: here a process group.
type group struct{ pid int }

func prepare(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func attach(cmd *exec.Cmd) (*group, error) { return &group{pid: cmd.Process.Pid}, nil }

// stop asks the group to end, or ends it at once when force is set.
func (g *group) stop(force bool) {
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	syscall.Kill(-g.pid, sig)
}

func (g *group) close() {}

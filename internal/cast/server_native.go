//go:build !js

package cast

import (
	"io"
	"os"
	"os/exec"
)

// server is a started MCP server: its stdin and stdout, a way to stop it,
// and a channel closed once it has exited.
type server struct {
	in   io.WriteCloser
	out  io.Reader
	kill func()
	done chan struct{}
}

// startServer starts s with this process's environment plus its own,
// in which $VAR and ${VAR} name variables of this process.
func startServer(s Server, stderr io.Writer) (*server, error) {
	cmd := exec.Command(s.Command, s.Args...)
	cmd.Dir = s.Cwd
	cmd.Env = os.Environ()
	for k, v := range s.Env {
		cmd.Env = append(cmd.Env, k+"="+os.ExpandEnv(v))
	}
	cmd.Stderr = stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &server{in: in, out: out, kill: func() { _ = cmd.Process.Kill() }, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(p.done) }()
	return p, nil
}

package devstore

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// localBin finds the bin directory of a PostgreSQL already installed on this
// machine (PG_BIN, the PATH, the Debian and Homebrew locations), newest first.
func localBin() string {
	var dirs []string
	if d := os.Getenv("PG_BIN"); d != "" {
		dirs = append(dirs, d)
	}
	if p, err := exec.LookPath("pg_ctl"); err == nil {
		dirs = append(dirs, filepath.Dir(p))
	}
	patterns := []string{"/usr/lib/postgresql/*/bin", "/usr/pgsql-*/bin", "/opt/homebrew/opt/postgresql@*/bin", "/usr/local/opt/postgresql@*/bin"}
	if runtime.GOOS == "windows" {
		// The EnterpriseDB installer.
		patterns = []string{filepath.Join(os.Getenv("ProgramFiles"), "PostgreSQL", "*", "bin")}
	}
	for _, pattern := range patterns {
		found, _ := filepath.Glob(pattern)
		sort.Sort(sort.Reverse(sort.StringSlice(found)))
		dirs = append(dirs, found...)
	}
	for _, d := range dirs {
		ok := true
		for _, tool := range []string{"pg_ctl", "initdb"} {
			if _, err := os.Stat(filepath.Join(d, tool+exe)); err != nil {
				ok = false
			}
		}
		if ok {
			return d
		}
	}
	return ""
}

// exe is the suffix of programs on this system.
var exe = map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]

// HasLocalPostgres reports whether a PostgreSQL install can be used instead of
// downloading one.
func HasLocalPostgres() bool { return localBin() != "" }

// startLocal runs a private cluster with the PostgreSQL found on this machine.
func startLocal(bin, dir string, port int) (*Store, error) {
	data := filepath.Join(dir, "data")
	run := filepath.Join(dir, "run")
	if err := os.MkdirAll(run, 0o700); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(data, "PG_VERSION")); err != nil {
		pwfile := filepath.Join(dir, "pwfile")
		if err := os.WriteFile(pwfile, []byte(password+"\n"), 0o600); err != nil {
			return nil, err
		}
		defer os.Remove(pwfile)
		if out, err := exec.Command(filepath.Join(bin, "initdb"), "-D", data, "-U", user,
			"--auth=scram-sha-256", "--pwfile="+pwfile, "-E", "UTF8").CombinedOutput(); err != nil {
			return nil, fmt.Errorf("initdb: %w\n%s", err, strings.TrimSpace(string(out)))
		}
	}
	options := fmt.Sprintf("-p %d -k %s -c listen_addresses=127.0.0.1", port, run)
	if runtime.GOOS == "windows" {
		// TCP only: no socket directory on Windows.
		options = fmt.Sprintf("-p %d -c listen_addresses=127.0.0.1", port)
	}
	start := exec.Command(filepath.Join(bin, "pg_ctl"), "start", "-D", data, "-w", "-t", "60",
		"-l", filepath.Join(dir, "postgres.log"), "-o", options)
	if out, err := runToFile(start, filepath.Join(dir, "pg_ctl.log")); err != nil {
		return nil, fmt.Errorf("pg_ctl start: %w\n%s", err, out)
	}
	return &Store{
		URL:      fmt.Sprintf("postgres://%s:%s@127.0.0.1:%d/postgres?sslmode=disable", user, password, port),
		Embedded: true,
		stop: func() error {
			out, err := exec.Command(filepath.Join(bin, "pg_ctl"), "stop", "-D", data, "-m", "fast", "-w").CombinedOutput()
			if err != nil {
				return fmt.Errorf("pg_ctl stop: %w\n%s", err, strings.TrimSpace(string(out)))
			}
			return nil
		},
	}, nil
}

// runToFile runs cmd with its output in a file rather than a pipe. On Windows
// pg_ctl starts the server with inherited handles, so the server would hold
// a pipe open and the wait for its end would never return.
func runToFile(cmd *exec.Cmd, name string) (string, error) {
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Run(); err != nil {
		out, _ := os.ReadFile(name)
		return strings.TrimSpace(string(out)), err
	}
	return "", nil
}

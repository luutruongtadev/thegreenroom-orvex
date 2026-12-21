package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devstore"
)

const devUsage = `orvex dev: run coding-agent workflows from the terminal

  orvex dev init [-example NAME [-yaml]]     prepare this project (orvex.dev.yaml, flows/)
  orvex dev up [-addr A] [-grpc A]           start the engine, its database and the step runner (keep it open)
  orvex dev run [-var k=v] [-task T] [-f] FLOW_FILE
                                             run the flow drawn in a BPMN, YAML or JSON file; -f follows it
  orvex dev status [RUN]                     list runs, or show one
  orvex dev logs RUN [STEP]                  output of the commands of a run
  orvex dev approve|reject RUN               answer the step that waits for you
  orvex dev cancel RUN                       stop a run
  orvex dev import FLOW_FILE                 load a flow without running it (run does this for you)
  orvex dev doctor                           check that everything needed is present

The database is a private PostgreSQL kept under ~/.orvex (ORVEX_HOME): the one
installed on this machine, else a downloaded copy. DATABASE_URL overrides it.`

// devState is what "orvex dev up" leaves for the other commands to find.
type devState struct {
	PID  int    `json:"pid"`
	Addr string `json:"addr"`
	GRPC string `json:"grpc"`
}

func devKit(args []string, out io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, devUsage)
		return nil
	}
	switch args[0] {
	case "up":
		return devUp(args[1:], out)
	case "doctor":
		return devDoctor(out)
	case "init":
		return devInit(args[1:], out)
	case "logs":
		return devLogs(args[1:], out)
	case "hook":
		// Claude Code runs this before each tool call of a step with gate on.
		input, err := io.ReadAll(io.LimitReader(os.Stdin, 8<<20))
		if err != nil {
			input = nil
		}
		if len(args) == 2 && args[1] == "--session" {
			return json.NewEncoder(out).Encode(sessionHook(input))
		}
		_, err = out.Write(append(devkit.AskGate(input, os.Getenv("ORVEX_GATE_URL"), os.Getenv("ORVEX_GATE_TOKEN")), '\n'))
		return err
	case "import", "run", "status", "approve", "reject", "cancel":
		c, err := newDevClient()
		if err != nil {
			return err
		}
		rest := args[1:]
		switch args[0] {
		case "import":
			return devImport(c, rest, out)
		case "run":
			return devRun(c, rest, out)
		case "status":
			return devStatus(c, rest, out)
		case "approve":
			return devDecide(c, rest, true, out)
		case "reject":
			return devDecide(c, rest, false, out)
		default:
			return devCancel(c, rest, out)
		}
	}
	return fmt.Errorf("unknown command %q\n%s", args[0], devUsage)
}

func devStatePath() (string, error) {
	home, err := devstore.Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "engine.json"), nil
}

// readDevState returns the engine this machine is running, if its process is
// still alive.
func readDevState() (*devState, error) {
	path, err := devStatePath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s devState
	if json.Unmarshal(data, &s) != nil || s.PID == 0 {
		return nil, nil
	}
	if !alive(s.PID) {
		return nil, nil
	}
	return &s, nil
}

func devUp(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("dev up", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:8788", "HTTP address of the engine")
	grpc := flags.String("grpc", "127.0.0.1:8789", "gRPC address for workers")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if running, err := readDevState(); err != nil {
		return err
	} else if running != nil {
		return fmt.Errorf("an engine is already running (pid %d, %s)", running.PID, running.Addr)
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	tenant, workers := "dev", []string{devkit.Worker}
	if cfg, err := devkit.Load(root); err == nil {
		tenant, workers = cfg.Tenant, cfg.Workers
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	os.Setenv("ORVEX_DEV_TENANT", tenant)
	fmt.Fprintln(out, "starting the database...")
	store, err := devstore.Start(io.Discard)
	if err != nil {
		return err
	}
	defer store.Stop()
	// The kit runs the engine for one developer on localhost: no login, and no
	// demo data mixed into their workflows.
	os.Setenv("DATABASE_URL", store.URL)
	os.Setenv("ORVEX_DEV", "1")
	os.Setenv("ORVEX_NO_DEMO", "1")
	os.Setenv("ORVEX_ADDR", *addr)
	os.Setenv("ORVEX_GRPC_ADDR", *grpc)
	path, err := devStatePath()
	if err != nil {
		return err
	}
	data, _ := json.Marshal(devState{PID: os.Getpid(), Addr: *addr, GRPC: *grpc})
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	defer os.Remove(path)
	gin.SetMode(gin.ReleaseMode)
	failed := make(chan error, 1)
	go func() { failed <- serveEngine() }()
	workersCtx, stopWorkers := context.WithCancel(context.Background())
	defer stopWorkers()
	go func() {
		// Wait for the engine to listen, so the worker does not start by retrying.
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if conn, err := net.DialTimeout("tcp", *grpc, time.Second); err == nil {
				conn.Close()
				break
			}
		}
		if err := runCommandWorker(workersCtx, root, *grpc, tenant, workers, func(f string, a ...any) { fmt.Fprintf(out, f+"\n", a...) }); err != nil {
			failed <- err
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	fmt.Fprintf(out, "engine ready: http://%s, tenant %s, running steps for %s (Ctrl-C to stop)\n", *addr, tenant, root)
	select {
	case err := <-failed:
		return err
	case <-stop:
		fmt.Fprintln(out, "stopping...")
		return nil
	}
}

type doctorCheck struct {
	name   string
	ok     bool
	must   bool // a failure here stops the kit from working
	detail string
}

func devDoctor(out io.Writer) error {
	var checks []doctorCheck
	add := func(name string, ok, must bool, detail string) {
		checks = append(checks, doctorCheck{name, ok, must, detail})
	}
	home, err := devstore.Home()
	if err == nil {
		err = os.MkdirAll(home, 0o700)
	}
	if err != nil {
		add("state directory", false, true, err.Error())
	} else {
		add("state directory", true, true, home)
	}
	if url := os.Getenv("DATABASE_URL"); url != "" {
		add("database", true, true, "DATABASE_URL")
	} else if os.Geteuid() == 0 {
		add("database", false, true, "embedded PostgreSQL cannot run as root: use a normal user or set DATABASE_URL")
	} else if port, err := devstore.Port(); err != nil {
		add("database", false, true, err.Error())
	} else if running, _ := readDevState(); running != nil {
		add("database", true, true, fmt.Sprintf("embedded, in use by the engine (pid %d)", running.PID))
	} else if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err != nil {
		add("database", false, true, fmt.Sprintf("port %d is busy (set ORVEX_DEV_PG_PORT)", port))
	} else {
		l.Close()
		add("database", true, true, fmt.Sprintf("private cluster on port %d using %s", port, postgresSource()))
	}
	if path, err := exec.LookPath("git"); err != nil {
		add("git", false, true, "needed to give each agent its own worktree")
	} else {
		add("git", true, true, path)
	}
	add("shell", true, true, devkit.ShellName())
	for _, agent := range []string{"claude", "codex"} {
		if path, err := exec.LookPath(agent); err != nil {
			add(agent, false, false, "not found on PATH (optional)")
		} else {
			add(agent, true, false, path)
		}
	}
	if s, _ := readDevState(); s != nil {
		conn, err := net.DialTimeout("tcp", s.Addr, time.Second)
		if err != nil {
			add("engine", false, false, fmt.Sprintf("pid %d is running but %s does not answer", s.PID, s.Addr))
		} else {
			conn.Close()
			add("engine", true, false, fmt.Sprintf("running at %s", s.Addr))
		}
	} else {
		add("engine", true, false, "not running (start it with: orvex dev up)")
	}
	broken := 0
	for _, c := range checks {
		mark := "ok  "
		if !c.ok {
			mark = "warn"
			if c.must {
				mark = "FAIL"
				broken++
			}
		}
		fmt.Fprintf(out, "%s  %-16s %s\n", mark, c.name, c.detail)
	}
	if broken > 0 {
		return fmt.Errorf("%d required check(s) failed", broken)
	}
	return nil
}

func postgresSource() string {
	if devstore.HasLocalPostgres() {
		return "the PostgreSQL installed here"
	}
	return "a PostgreSQL downloaded on first use"
}

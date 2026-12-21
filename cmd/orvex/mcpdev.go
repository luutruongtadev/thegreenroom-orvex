package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devkit"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devstore"
)

// This mode never starts the headless command worker. A project file cannot
// launch an agent simply because the editor connected to MCP.
type devMCP struct {
	runner *devkit.Runner
	jobs   map[string]*sessionJob
	root   string
	claude bool
	e      *engine.Engine
}

func serveDevMCP(in io.Reader, out io.Writer, claude bool) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	d := &devMCP{root: root, claude: claude, runner: &devkit.Runner{Root: root}, jobs: map[string]*sessionJob{}}
	base, err := agentBase()
	if err != nil {
		return err
	}
	// Keep the protocol handshake responsive during the first Postgres download.
	lifetime, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	// Claude may terminate its stdio child without sending EOF. Wake the
	// scanner on signal so the owned database and hooks are always closed.
	if in == os.Stdin {
		r, w := io.Pipe()
		defer r.Close()
		go func() { _, err := io.Copy(w, os.Stdin); _ = w.CloseWithError(err) }()
		go func() { <-lifetime.Done(); _ = w.Close() }()
		in = r
	}
	stopped := make(chan struct{})
	ready := make(chan struct{})
	var startup error
	var store *devstore.Store
	go func() {
		defer close(stopped)
		store, startup = devstore.Start(io.Discard)
		if startup != nil {
			close(ready)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		d.e, startup = engine.Open(ctx, store.URL)
		cancel()
		close(ready)
		if startup != nil {
			return
		}
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-lifetime.Done():
				return
			case <-ticker.C:
				_ = d.e.Tick(lifetime)
			}
		}
	}()
	defer func() {
		stop()
		<-stopped
		if d.e != nil {
			for _, j := range d.jobs {
				j.stop()
			}
			d.e.Close()
		}
		store.Stop()
	}()
	flows := flowTools()
	if claude {
		for _, tool := range flows {
			tool.Schema["properties"].(object)["_orvex"] = object{"type": "string", "description": "Reserved for the plugin hook. Omit."}
		}
	}
	tools := append(toolsList(base != ""), flows...)
	return mcpLoop(in, out, tools, func(ctx context.Context, name string, args json.RawMessage) (any, error) {
		for _, tool := range toolsList(base != "") {
			if tool.Name == name {
				return callTool(ctx, base, name, args)
			}
		}
		if name == "orvex_flow_plan" || name == "orvex_dry_run" {
			if claude {
				_, clean, e := takeTicket(name, args, toolUseID(ctx))
				if e != nil {
					return nil, e
				}
				args = clean
			}
			return d.flow(ctx, name, args, sessionIdentity{})
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ready:
		}
		if startup != nil {
			return nil, fmt.Errorf("local engine unavailable, check orvex dev doctor and reconnect MCP")
		}
		who := sessionIdentity{Owner: "stdio"}
		if claude {
			var err error
			who, args, err = takeTicket(name, args, toolUseID(ctx))
			if err != nil {
				return nil, err
			}
		}
		cancelCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		unwatch := context.AfterFunc(lifetime, cancel)
		defer unwatch()
		return d.flow(cancelCtx, name, args, who)
	}, 2*time.Minute)
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/devstore"
)

// This mode never starts the headless command worker. A project file cannot
// launch an agent simply because the editor connected to MCP.
type devMCP struct {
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
	d := &devMCP{root: root, claude: claude}
	base, err := agentBase()
	if err != nil {
		return err
	}
	// Keep the protocol handshake responsive during the first Postgres download.
	ready := make(chan struct{})
	var startup error
	var store *devstore.Store
	go func() {
		defer close(ready)
		store, startup = devstore.Start(io.Discard)
		if startup != nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		d.e, startup = engine.Open(ctx, store.URL)
	}()
	defer func() {
		<-ready
		if d.e != nil {
			d.e.Close()
		}
		store.Stop()
	}()
	tools := toolsList(base != "")
	return mcpLoop(in, out, tools, func(ctx context.Context, name string, args json.RawMessage) (any, error) {
		for _, tool := range toolsList(base != "") {
			if tool.Name == name {
				return callTool(ctx, base, name, args)
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ready:
		}
		if startup != nil {
			return nil, fmt.Errorf("local engine unavailable, check orvex dev doctor and reconnect MCP")
		}
		return nil, fmt.Errorf("unknown tool, refresh tools/list")
	}, 2*time.Minute)
}

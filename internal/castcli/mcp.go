package castcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/mcpserve"
	"io"
	"sync"
	"sync/atomic"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
)

// castLoop serves Castwork over MCP stdio. Unlike mcpLoop it keeps reading
// while a tool call runs, so a call that needs approval can ask the person
// with MCP elicitation and get the client's answer. Requests are still
// answered one at a time, in the order they came.
func castLoop(input io.Reader, output io.Writer, tools []mcpserve.Tool, call func(context.Context, string, json.RawMessage) (any, error)) error {
	var (
		sendMu  sync.Mutex
		enc     = json.NewEncoder(output)
		sendErr error
	)
	send := func(v any) error {
		sendMu.Lock()
		defer sendMu.Unlock()
		err := enc.Encode(v)
		if err != nil && sendErr == nil {
			sendErr = err
		}
		return err
	}

	var (
		waitMu  sync.Mutex
		waiting = map[string]chan []byte{}
		next    int
		canAsk  atomic.Bool
		gone    = make(chan struct{}) // closed once the client stops sending
	)
	ask := func(ctx context.Context, message string, schema map[string]any) (string, map[string]any, error) {
		if !canAsk.Load() {
			return "", nil, errors.New("the client cannot ask the person (no elicitation capability)")
		}
		waitMu.Lock()
		next++
		id := fmt.Sprintf("castwork-%d", next)
		answer := make(chan []byte, 1)
		waiting[id] = answer
		waitMu.Unlock()
		defer func() {
			waitMu.Lock()
			delete(waiting, id)
			waitMu.Unlock()
		}()
		if err := send(object{"jsonrpc": "2.0", "id": id, "method": "elicitation/create", "params": object{"message": message, "requestedSchema": schema}}); err != nil {
			return "", nil, err
		}
		select {
		case raw := <-answer:
			var r struct {
				Result *struct {
					Action  string
					Content map[string]any
				}
				Error *struct{ Message string }
			}
			switch {
			case json.Unmarshal(raw, &r) != nil:
				return "", nil, errors.New("unreadable elicitation answer")
			case r.Error != nil:
				return "", nil, errors.New(r.Error.Message)
			case r.Result == nil:
				return "", nil, errors.New("elicitation answer without a result")
			}
			return r.Result.Action, r.Result.Content, nil
		case <-ctx.Done():
			_ = send(object{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": object{"requestId": id, "reason": "no answer in time; the run is paused"}})
			return "", nil, ctx.Err()
		case <-gone:
			return "", nil, errors.New("the client closed the connection")
		}
	}
	base := cast.WithAsker(context.Background(), ask)

	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 65536), 4<<20)
	prev := make(chan struct{})
	close(prev)
	for scan.Scan() {
		line := append([]byte(nil), scan.Bytes()...)
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Capabilities map[string]json.RawMessage
			}
		}
		if json.Unmarshal(line, &m) == nil {
			if m.Method == "" && len(m.ID) > 0 {
				// An answer to a question we asked.
				var id string
				_ = json.Unmarshal(m.ID, &id)
				waitMu.Lock()
				answer := waiting[id]
				waitMu.Unlock()
				if answer != nil {
					select {
					case answer <- line:
					default:
					}
				}
				continue
			}
			if m.Method == "initialize" {
				_, ok := m.Params.Capabilities["elicitation"]
				canAsk.Store(ok)
			}
		}
		mine := make(chan struct{})
		go func(prev <-chan struct{}) {
			defer close(mine)
			<-prev
			if response, ok := (mcpserve.Server{Name: "castwork", Version: prog.Version, Tools: tools, Call: call}).Respond(base, line); ok {
				_ = send(response)
			}
		}(prev)
		prev = mine
	}
	close(gone)
	<-prev
	if err := scan.Err(); err != nil {
		return err
	}
	sendMu.Lock()
	defer sendMu.Unlock()
	return sendErr
}

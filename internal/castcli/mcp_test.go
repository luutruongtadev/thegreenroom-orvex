package castcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/internal/cast"
)

// A tool call can ask the client through elicitation while the loop keeps
// reading; a client without the capability is not asked.
func TestCastLoopElicitation(t *testing.T) {
	call := func(ctx context.Context, name string, _ json.RawMessage) (any, error) {
		ask := cast.AskerFrom(ctx)
		if ask == nil {
			return nil, errors.New("no asker")
		}
		action, content, err := ask(ctx, "may I?", map[string]any{"type": "object"})
		if err != nil {
			return map[string]string{"asked": "error: " + err.Error()}, nil
		}
		return map[string]any{"action": action, "content": content}, nil
	}
	for _, c := range []struct {
		init, want string
	}{
		{`{"capabilities":{"elicitation":{}}}`, `"action":"accept","content":{"approve":true}`},
		{`{"capabilities":{}}`, `no elicitation capability`},
	} {
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- castLoop(inR, outW, nil, call); outW.Close() }()
		lines := bufio.NewScanner(outR)
		write := func(s string) {
			if _, err := io.WriteString(inW, s+"\n"); err != nil {
				t.Fatal(err)
			}
		}
		read := func() string {
			if !lines.Scan() {
				t.Fatal("no line", lines.Err())
			}
			return lines.Text()
		}
		write(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":` + c.init + `}`)
		if l := read(); !strings.Contains(l, `"protocolVersion"`) {
			t.Fatal(l)
		}
		write(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"x","arguments":{}}}`)
		l := read()
		if strings.Contains(c.init, "elicitation") {
			var q struct {
				ID     string
				Method string
				Params struct{ Message string }
			}
			if err := json.Unmarshal([]byte(l), &q); err != nil || q.Method != "elicitation/create" || q.Params.Message != "may I?" {
				t.Fatal(l)
			}
			// A ping while the call waits is answered after it, in order.
			write(`{"jsonrpc":"2.0","id":3,"method":"ping"}`)
			time.Sleep(20 * time.Millisecond)
			write(`{"jsonrpc":"2.0","id":"` + q.ID + `","result":{"action":"accept","content":{"approve":true}}}`)
			l = read()
		}
		if !strings.Contains(l, `"id":2`) || !strings.Contains(strings.ReplaceAll(l, `\"`, `"`), c.want) {
			t.Fatal(l)
		}
		if strings.Contains(c.init, "elicitation") {
			if l := read(); !strings.Contains(l, `"id":3`) {
				t.Fatal(l)
			}
		}
		inW.Close()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

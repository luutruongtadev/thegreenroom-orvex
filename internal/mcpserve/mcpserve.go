// Package mcpserve is the stdio MCP server loop shared by orvex and
// castwork: initialize, ping, tools/list and tools/call, one JSON-RPC
// message per line.
package mcpserve

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"
)

type object = map[string]any

// Tool is one entry of tools/list.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"inputSchema"`
}

// Server answers MCP requests with its tools.
type Server struct {
	Name, Version string
	Tools         []Tool
	Call          func(ctx context.Context, name string, args json.RawMessage) (any, error)
	// Timeout bounds one tool call; zero leaves it unbounded.
	Timeout time.Duration
}

type toolUseKey struct{}

// ToolUseID is the tool_use_id Claude Code put in the call's _meta, which
// the model cannot set.
func ToolUseID(ctx context.Context) string { id, _ := ctx.Value(toolUseKey{}).(string); return id }

// WithToolUse sets what ToolUseID returns.
func WithToolUse(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, toolUseKey{}, id)
}

// Loop answers the requests of input one at a time.
func (s Server) Loop(input io.Reader, output io.Writer) error {
	enc := json.NewEncoder(output)
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 65536), 4<<20)
	for scan.Scan() {
		response, ok := s.Respond(context.Background(), scan.Bytes())
		if !ok {
			continue
		}
		if err := enc.Encode(response); err != nil {
			return err
		}
	}
	return scan.Err()
}

// Respond answers one JSON-RPC message, or returns false for one that
// takes no answer.
func (s Server) Respond(base context.Context, line []byte) (map[string]any, bool) {
	var req struct {
		JSONRPC string
		ID      json.RawMessage
		Method  string
		Params  json.RawMessage
	}
	response := object{"jsonrpc": "2.0", "id": nil}
	fail := func(code int, msg string) { response["error"] = object{"code": code, "message": msg} }
	if json.Unmarshal(line, &req) != nil {
		fail(-32700, "Parse error")
	} else if req.JSONRPC != "2.0" || req.Method == "" {
		fail(-32600, "Invalid request")
	} else if len(req.ID) == 0 {
		return nil, false
	} else {
		response["id"] = req.ID
		switch req.Method {
		case "initialize":
			var p struct{ ProtocolVersion string }
			_ = json.Unmarshal(req.Params, &p)
			version := "2025-06-18"
			switch p.ProtocolVersion {
			case "2024-11-05", "2025-03-26", "2025-11-25":
				version = p.ProtocolVersion
			}
			response["result"] = object{"protocolVersion": version, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": s.Name, "version": s.Version}}
		case "ping":
			response["result"] = object{}
		case "tools/list":
			tools := s.Tools
			if tools == nil {
				tools = []Tool{}
			}
			response["result"] = object{"tools": tools}
		case "tools/call":
			var p struct {
				Name      string
				Arguments json.RawMessage
				Meta      map[string]any `json:"_meta"`
			}
			if json.Unmarshal(req.Params, &p) != nil || p.Name == "" {
				fail(-32602, "Invalid tool parameters")
				break
			}
			ctx, cancel := context.WithCancel(base)
			if s.Timeout > 0 {
				ctx, cancel = context.WithTimeout(base, s.Timeout)
			}
			if id, _ := p.Meta["claudecode/toolUseId"].(string); id != "" {
				ctx = WithToolUse(ctx, id)
			}
			result, e := s.Call(ctx, p.Name, p.Arguments)
			cancel()
			raw, marshalErr := json.Marshal(result)
			if e == nil {
				e = marshalErr
			}
			if len(raw) > 4<<20 {
				e = errors.New("result too large, reduce suite size")
			}
			if e != nil {
				raw = []byte(e.Error())
			}
			response["result"] = object{"content": []object{{"type": "text", "text": string(raw)}}, "isError": e != nil}
		default:
			fail(-32601, "Method not found")
		}
	}
	return response, true
}

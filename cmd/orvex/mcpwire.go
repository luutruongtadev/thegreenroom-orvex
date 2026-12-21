package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// The MCP stdio plumbing that both the orvex binary and Castwork's build
// for Node use. Keep this file free of engine and Dev Kit imports.

// Stdio only. The caller cannot supply a URL, credential, file path or tenant.
type object = map[string]any
type agentTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Schema      object `json:"inputSchema"`
}

// toolUseKey carries the tool_use_id that Claude Code puts in a call's _meta.
type toolUseKey struct{}

func toolUseID(ctx context.Context) string { id, _ := ctx.Value(toolUseKey{}).(string); return id }

// mcpRespond answers one JSON-RPC message, or returns false for one that
// takes no answer. A timeout of zero leaves tool calls unbounded.
func mcpRespond(base context.Context, line []byte, tools []agentTool, call func(context.Context, string, json.RawMessage) (any, error), timeout time.Duration) (object, bool) {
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
			response["result"] = object{"protocolVersion": version, "capabilities": object{"tools": object{}}, "serverInfo": object{"name": "orvex", "version": buildVersion}}
		case "ping":
			response["result"] = object{}
		case "tools/list":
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
			if timeout > 0 {
				ctx, cancel = context.WithTimeout(base, timeout)
			}
			if id, _ := p.Meta["claudecode/toolUseId"].(string); id != "" {
				ctx = context.WithValue(ctx, toolUseKey{}, id)
			}
			result, e := call(ctx, p.Name, p.Arguments)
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

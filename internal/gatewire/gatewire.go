// Package gatewire holds the messages a Dev Kit step's gate exchanges with
// the hook and with Castwork. It imports nothing, so Castwork's build for
// Node can use it without the rest of the Dev Kit.
package gatewire

// Request is what the hook sends for one tool call of an agent.
type Request struct {
	Event     string         `json:"event,omitempty"`
	Tool      string         `json:"tool"`
	Args      map[string]any `json:"args"`
	ToolUseID string         `json:"toolUseId,omitempty"`
	// Mode is Claude Code's permission_mode. Some modes show no dialog.
	Mode string `json:"mode,omitempty"`
	// Parent is the tool_use_id of the agent's call that made this one:
	// Castwork's codemode asks for each tool call its code makes.
	Parent string `json:"parent,omitempty"`
}

// Answer is the gate's decision about one tool call.
type Answer struct {
	Ask    bool   `json:"ask,omitempty"`
	Allow  bool   `json:"allow"`
	Reason string `json:"reason"`
}

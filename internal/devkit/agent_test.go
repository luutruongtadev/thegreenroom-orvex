package devkit

import (
	"context"
	"io"
	"testing"
)

// Claude Code sends one event per content block, each carrying the usage of
// the whole message: it must be counted once.
func TestClaudeUsageCountedOncePerMessage(t *testing.T) {
	p := &claudeParser{ctx: context.Background(), log: io.Discard, open: &toolIndex{}}
	for _, line := range []string{
		`{"type":"assistant","message":{"id":"m1","model":"x","content":[{"type":"thinking","thinking":"..."}],"usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":5}}}`,
		`{"type":"assistant","message":{"id":"m1","model":"x","content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":5}}}`,
		`{"type":"assistant","message":{"id":"m2","model":"x","content":[{"type":"text","text":"bye"}],"usage":{"input_tokens":1,"output_tokens":1}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"bye","total_cost_usd":0.5}`,
	} {
		p.event([]byte(line))
	}
	if p.tokens != 105+2 {
		t.Fatal(p.tokens)
	}
	if r := p.done(); r.text != "bye" || r.failed {
		t.Fatalf("%+v", r)
	}
}

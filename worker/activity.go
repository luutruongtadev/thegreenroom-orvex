package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Kinds of agent activity shown in Operations.
const (
	Model    = "model"
	Tool     = "tool"
	File     = "file"
	Memory   = "memory"
	Subagent = "subagent"
	Note     = "note"
)

// Span is one agent activity inside a job, from Start to End. Its methods
// are safe on a nil Span and from several goroutines.
type Span struct {
	r     *reporter
	id    string
	state *workerpb.Activity
	ended bool
}

// Start reports that the agent began an activity and returns a context
// that nests later activities under it: pass that context to a subagent
// and its own calls appear beneath it. Outside a job handler it returns a
// span that records nothing, so agent code also runs in tests.
//
//	ctx, call := worker.Start(ctx, worker.Tool, "lookup_po")
//	call.Set("po", po)
//	result, err := lookup(ctx, po)
//	call.End(err)
func Start(ctx context.Context, kind, name string) (context.Context, *Span) {
	r, _ := ctx.Value(reporterKey{}).(*reporter)
	if r == nil {
		return ctx, nil
	}
	parent, _ := ctx.Value(spanKey{}).(*Span)
	s := r.start(parent, kind, name)
	return context.WithValue(ctx, spanKey{}, s), s
}

// Set adds metadata such as the model, a file path, read or write, or a
// memory key. Values must encode as JSON.
func (s *Span) Set(key string, value any) *Span {
	if s == nil {
		return s
	}
	s.r.update(s, func(a *workerpb.Activity) {
		if err := setAttribute(a, key, value); err != nil {
			s.r.logf("orvex activity %s: attribute %s: %v", s.id, key, err)
		}
	})
	return s
}

// Usage records tokens and cost in millionths of the account currency.
func (s *Span) Usage(inputTokens, outputTokens, costMicros int64) *Span {
	if s == nil {
		return s
	}
	s.r.update(s, func(a *workerpb.Activity) {
		a.InputTokens, a.OutputTokens, a.CostMicros = inputTokens, outputTokens, costMicros
	})
	return s
}

// Record attaches the input and output, such as tool arguments and result.
// The engine discards them unless it runs with ORVEX_CAPTURE_AGENT_CONTENT=1.
func (s *Span) Record(input, output any) *Span {
	if s == nil {
		return s
	}
	s.r.update(s, func(a *workerpb.Activity) {
		var err error
		if a.Input, err = value(input); err == nil {
			a.Output, err = value(output)
		}
		if err != nil {
			s.r.logf("orvex activity %s: record: %v", s.id, err)
		}
	})
	return s
}

// End finishes the activity, as an error when err is not nil. Later calls
// are ignored.
func (s *Span) End(err error) {
	if s == nil {
		return
	}
	s.r.update(s, func(a *workerpb.Activity) {
		if s.ended {
			return
		}
		s.ended = true
		a.Status, a.Finished = "ok", timestamppb.Now()
		if err != nil {
			a.Status, a.Error = "error", err.Error()
		}
	})
}

type reporterKey struct{}
type spanKey struct{}

// reporter batches the activities of one job attempt. Reporting never fails
// the job: errors are logged and the work goes on.
type reporter struct {
	flushMu  sync.Mutex // The gate and periodic reporter may flush concurrently.
	mu       sync.Mutex
	c        workerpb.WorkerClient
	key      *workerpb.JobKey
	logf     func(string, ...any)
	next     int
	pending  []*workerpb.Activity
	disabled bool
	// lost stops the job's handler: ABORTED means the engine took the job
	// back, for a lost lease or because the step went over its budget.
	lost func()
	// release gives back the job's concurrency slot while it waits for a
	// person. Safe to call more than once.
	release func()
}

const maxPending = 2000

func (r *reporter) start(parent *Span, kind, name string) *Span {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	s := &Span{r: r, id: fmt.Sprintf("a%d", r.next)}
	s.state = &workerpb.Activity{Id: s.id, Kind: kind, Name: name, Status: "running", Started: timestamppb.Now()}
	if parent != nil {
		s.state.Parent = parent.id
	}
	r.queue(s.state)
	return s
}

// update changes a span and queues its new state, replacing an unsent one
// in place so a parent always precedes its children.
func (r *reporter) update(s *Span, change func(*workerpb.Activity)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.ended {
		return
	}
	change(s.state)
	r.queue(s.state)
}

func (r *reporter) queue(a *workerpb.Activity) {
	if r.disabled {
		return
	}
	snapshot := proto(a)
	for n, p := range r.pending {
		if p.Id == a.Id {
			r.pending[n] = snapshot
			return
		}
	}
	if len(r.pending) >= maxPending {
		return
	}
	r.pending = append(r.pending, snapshot)
}

// flush sends what is queued, 100 activities per call.
func (r *reporter) flush(ctx context.Context) {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	for {
		r.mu.Lock()
		if r.disabled || len(r.pending) == 0 {
			r.mu.Unlock()
			return
		}
		batch := append([]*workerpb.Activity(nil), r.pending[:min(len(r.pending), 100)]...)
		r.mu.Unlock()
		_, err := r.c.ReportActivity(ctx, &workerpb.ReportActivityRequest{Job: r.key, Activities: batch})
		r.mu.Lock()
		switch status.Code(err) {
		case codes.OK:
			// Drop what was sent unless it changed meanwhile.
			sent := map[string]*workerpb.Activity{}
			for _, a := range batch {
				sent[a.Id] = a
			}
			kept := r.pending[:0]
			for _, p := range r.pending {
				if sent[p.Id] != p {
					kept = append(kept, p)
				}
			}
			r.pending = kept
		case codes.Unimplemented, codes.Aborted, codes.PermissionDenied, codes.InvalidArgument:
			// An older engine, a lost lease or a rejected batch: stop reporting.
			r.logf("orvex activity %s/%s: %v; no further activity is reported for this job", r.key.InstanceId, r.key.Step, err)
			r.disabled, r.pending = true, nil
			if status.Code(err) == codes.Aborted && r.lost != nil {
				r.lost()
			}
		default:
			r.logf("orvex activity %s/%s: %v", r.key.InstanceId, r.key.Step, err)
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
	}
}

func proto(a *workerpb.Activity) *workerpb.Activity {
	// Copy field by field: the fields set later are replaced, never mutated.
	return &workerpb.Activity{Id: a.Id, Parent: a.Parent, Kind: a.Kind, Name: a.Name, Status: a.Status,
		Started: a.Started, Finished: a.Finished, InputTokens: a.InputTokens, OutputTokens: a.OutputTokens,
		CostMicros: a.CostMicros, Attributes: a.Attributes, Input: a.Input, Output: a.Output, Error: a.Error}
}

func setAttribute(a *workerpb.Activity, key string, v any) error {
	val, err := value(v)
	if err != nil {
		return err
	}
	fields := map[string]*structpb.Value{}
	if a.Attributes != nil {
		for k, x := range a.Attributes.Fields {
			fields[k] = x
		}
	}
	fields[key] = val
	a.Attributes = &structpb.Struct{Fields: fields}
	return nil
}

// value converts through JSON, so slices of any type and structs work.
func value(v any) (*structpb.Value, error) {
	if v == nil {
		return nil, nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := &structpb.Value{}
	return out, protojson.Unmarshal(raw, out)
}

// runReporter flushes every interval until stop, then once more.
func runReporter(ctx context.Context, r *reporter, every time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			r.flush(ctx)
			return
		case <-t.C:
			r.flush(ctx)
		}
	}
}

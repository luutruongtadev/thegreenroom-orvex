package worker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

// ErrDenied reports that the action rules or an approver did not permit
// an action. Do not take the action.
var ErrDenied = errors.New("orvex: action not permitted")

// ErrParked reports that Gate released the job until a person decides the
// action (see Park). The attempt is over: return it from the handler,
// which then reports nothing. The job comes back with a new lease when
// the action is decided, and Gate then returns that decision at once.
var ErrParked = errors.New("orvex: job parked until the action is decided")

// GateOption changes how Gate waits for a decision.
type GateOption func(*gateOptions)

type gateOptions struct{ park bool }

// Park makes Gate release the job when the action has to wait for a
// person, instead of holding it, and return ErrParked. The handler then
// runs again from its start once the action is decided, so use it only
// when the agent can be run again up to this point, for example because
// its earlier steps are reads or deduplicate with the idempotency key.
func Park() GateOption { return func(o *gateOptions) { o.park = true } }

// Decision is the outcome of Gate.
type Decision struct {
	// Status is allowed, denied, approved or rejected.
	Status, Reason string
	// Rule is the index of the deciding rule, or -1 when none matched.
	Rule int
	// Decider and Note record who approved or rejected, and why.
	Decider, Note string
}

// Gate asks Orvex whether the agent may call tool with args, under the
// action rules of the job's step, and waits while a person decides. Call
// it right before an action with side effects, and act only when it
// returns nil:
//
//	if _, err := worker.Gate(ctx, "transfer_money", map[string]any{"amount": n}); err != nil {
//		return nil, err // denied, rejected or not decided before ctx ended
//	}
//	transfer(ctx, n)
//
// The decision is keyed by tool and args, so a retried job asking for the
// same action gets the same decision instead of a second approval. Gate
// called outside a job handler of Run fails closed with ErrDenied. While it
// waits for a person the job stops counting against Options.Concurrency. When
// ctx carries a Span from Start, the decision appears beneath it.
func Gate(ctx context.Context, tool string, args map[string]any, opts ...GateOption) (Decision, error) {
	var o gateOptions
	for _, opt := range opts {
		opt(&o)
	}
	r, _ := ctx.Value(reporterKey{}).(*reporter)
	if r == nil {
		return Decision{Status: "denied", Rule: -1}, fmt.Errorf("%w: Gate needs the context of a job handler", ErrDenied)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return Decision{}, err
	}
	sum := sha256.Sum256(append([]byte(tool+"\x00"), raw...))
	key := tool + ":" + hex.EncodeToString(sum[:8])
	s := &structpb.Struct{}
	if args != nil {
		if err := protojson.Unmarshal(raw, s); err != nil {
			return Decision{}, err
		}
	}
	req := &workerpb.RequestActionRequest{Job: r.key, Key: key, Tool: tool, Args: s}
	if span, _ := ctx.Value(spanKey{}).(*Span); span != nil {
		req.Activity = span.id
		// The engine places the decision beneath the span once it knows it.
		r.flush(ctx)
	}
	res, err := retry(ctx, func(call context.Context) (*workerpb.ActionResult, error) {
		return r.c.RequestAction(call, req)
	})
	if err == nil && res.Status == "pending" {
		if o.park {
			r.flush(ctx) // report what the agent did before the lease goes
			_, perr := r.c.ParkJob(ctx, &workerpb.ParkJobRequest{Job: r.key, Key: key})
			switch {
			case perr == nil:
				r.mu.Lock()
				r.disabled, r.pending = true, nil // the lease is gone
				r.mu.Unlock()
				return Decision{Status: "pending"}, ErrParked
			case status.Code(perr) != codes.Aborted:
				return Decision{}, perr
			}
			// Aborted: decided meanwhile, or the lease is lost. Wait finds out.
		} else if r.release != nil {
			// A job waiting for a person does not count against Concurrency.
			r.release()
		}
	}
	for err == nil && res.Status == "pending" {
		res, err = retry(ctx, func(call context.Context) (*workerpb.ActionResult, error) {
			return r.c.WaitAction(call, &workerpb.WaitActionRequest{Job: r.key, Key: key, WaitSeconds: 25})
		})
	}
	if err != nil {
		return Decision{}, err
	}
	d := Decision{Status: res.Status, Reason: res.Reason, Rule: int(res.Rule), Decider: res.Decider, Note: res.Note}
	if d.Status != "allowed" && d.Status != "approved" {
		why := d.Reason
		if d.Note != "" {
			why = d.Decider + ": " + d.Note
		}
		return d, fmt.Errorf("%w: %s %s (%s)", ErrDenied, tool, d.Status, why)
	}
	return d, nil
}

// retry repeats a call that failed for a reason a retry can fix, such as
// an unavailable server, until ctx ends.
func retry(ctx context.Context, call func(context.Context) (*workerpb.ActionResult, error)) (*workerpb.ActionResult, error) {
	backoff := 500 * time.Millisecond
	for {
		attempt, cancel := context.WithTimeout(ctx, 40*time.Second)
		res, err := call(attempt)
		cancel()
		// ABORTED means the lease is lost: do not wait for a decision.
		if err == nil || !transient(err) || status.Code(err) == codes.Aborted || ctx.Err() != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return res, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, 10*time.Second)
	}
}

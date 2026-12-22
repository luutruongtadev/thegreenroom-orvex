package engine

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
)

type Event struct {
	EventID        int64
	ID             string
	Revision       int64
	Action, Status string
	Created        time.Time
}

// Events returns unacknowledged transitions. Consumers deduplicate by tenant and EventID.
func (e *Engine) Events(ctx context.Context, t string) ([]Event, error) {
	rows, err := e.db.Query(ctx, `SELECT event_id,id,revision,action,status,created FROM orvex_outbox WHERE tenant=$1 AND delivered IS NULL ORDER BY event_id LIMIT 100`, t)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
}
func (e *Engine) Ack(ctx context.Context, t string, event int64) (bool, error) {
	tag, err := e.db.Exec(ctx, `UPDATE orvex_outbox SET delivered=coalesce(delivered,clock_timestamp()) WHERE tenant=$1 AND event_id=$2`, t, event)
	if err == nil && tag.RowsAffected() == 0 {
		return false, pgx.ErrNoRows
	}
	return err == nil, err
}

// Replay re-evaluates routing with recorded post-handler variables and database time.
// Operational revisions are checkpoints. No workers run and no state is written.
func (e *Engine) Replay(ctx context.Context, t, id string) (int, error) {
	h, err := e.History(ctx, t, id)
	if err != nil {
		return 0, err
	}
	if len(h) == 0 {
		return 0, pgx.ErrNoRows
	}
	var d Definition
	err = e.db.QueryRow(ctx, "SELECT definition FROM orvex_definitions WHERE tenant=$1 AND process=$2 AND version=$3", t, h[0].Process, h[0].Version).Scan(&d)
	if err != nil {
		return 0, err
	}
	var prev Instance
	count := 0
	for _, i := range h {
		if i.At.IsZero() {
			return count, fmt.Errorf("revision %d lacks recorded time", i.Revision)
		}
		if i.Revision != prev.Revision+1 {
			return count, fmt.Errorf("history gap at %d", i.Revision)
		}
		if i.Action == "complete" || i.Action == "wake" || i.Action == "correlate" || i.Action == "timeout" || i.Action == "return" || i.Action == "throw" {
			if err := prev.focus(i.Handled, prev.Revision); err != nil {
				return count, err
			}
		}
		// An error nothing caught left the wait in place as an incident.
		moved := i.Action == "throw" && (i.Status == "cancelled" || !slices.ContainsFunc(i.Waits, func(w Wait) bool { return w.Step == i.Handled }))
		if moved || i.Action == "return" || i.Action == "start" || i.Action == "complete" || i.Action == "correlate" || i.Action == "timeout" || (i.Action == "wake" && prev.Status == "timer") {
			branches := maps.Clone(i.Branches)
			if branches == nil {
				branches = verify.Branches{}
			}
			for key, view := range prev.Branches {
				if _, ok := branches[key]; ok {
					continue
				}
				// A join in this transition dropped the branch. Conditions
				// before it still read its view with what changed now.
				view = maps.Clone(view)
				for k, v := range i.Variables {
					if !reflect.DeepEqual(prev.Variables[k], v) {
						if view == nil {
							view = map[string]any{}
						}
						view[k] = v
					}
				}
				branches[key] = view
			}
			prev.Variables = maps.Clone(i.Variables)
			prev.Branches = branches
			prev.Action = "replay"
			prev.Raised, prev.Finished, prev.Sent, prev.recorded = nil, false, nil, &i
			prev.Part = i.Part
			if i.Action == "throw" {
				prev.Raised = &Raised{Code: i.Thrown}
			}
			prev.outside = func(string) (bool, error) { return i.Status == "cancelled", nil }
			if i.Action == "timeout" {
				prev.Action = "timeout"
			}
			var input map[string]any
			if i.Action == "start" {
				input = i.Variables
			}
			if err := prev.advance(ctx, d.of(i), input, i.At); err != nil {
				return count, err
			}
			if prev.Status != i.Status || prev.Step != i.Step || !slices.Equal(prev.Path, i.Path) || !slices.Equal(prev.Decisions, i.Decisions) {
				return count, fmt.Errorf("routing mismatch at revision %d", i.Revision)
			}
			count++
		}
		prev = i
	}
	return count, nil
}

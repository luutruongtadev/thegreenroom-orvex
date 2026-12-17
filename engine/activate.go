package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Limits for Activate. The lease lasts 30 seconds, so a batch should be
// small enough for the worker to start heartbeats before it expires.
const (
	MaxActivate = 32
	MaxWait     = 60 * time.Second
)

// signal wakes every Activate call waiting in this process.
func (e *Engine) signal() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ready != nil {
		close(e.ready)
		e.ready = nil
	}
}

func (e *Engine) changed() <-chan struct{} {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.ready == nil {
		e.ready = make(chan struct{})
	}
	return e.ready
}

// Activate claims up to max jobs for worker. When none are available it
// waits up to wait for the first one, then returns what it claimed; an
// empty result is not an error. Transitions in this process wake it at
// once. It also polls every second, for jobs created by other replicas.
// Each claim has its own lease of the given duration (zero means
// DefaultLease): heartbeat, complete or fail them one by one.
func (e *Engine) Activate(ctx context.Context, tenant, worker string, max int, wait, lease time.Duration) ([]Claim, error) {
	if worker == "" {
		return nil, fmt.Errorf("worker required")
	}
	if max < 1 || max > MaxActivate {
		return nil, fmt.Errorf("max jobs must be between 1 and %d", MaxActivate)
	}
	if wait < 0 || wait > MaxWait {
		return nil, fmt.Errorf("wait must be between 0 and %s", MaxWait)
	}
	if lease == 0 {
		lease = DefaultLease
	}
	if lease < MinLease || lease > MaxLease || lease%time.Second != 0 {
		return nil, fmt.Errorf("lease must be whole seconds between %s and %s", MinLease, MaxLease)
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		// Subscribe before claiming so a job committed in between still wakes us.
		ready := e.changed()
		jobs := []Claim{}
		for len(jobs) < max {
			j, err := e.claim(ctx, tenant, worker, lease)
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				// Keep the jobs already leased; they expire if the caller drops them.
				if len(jobs) > 0 {
					return jobs, nil
				}
				return nil, err
			}
			jobs = append(jobs, j)
		}
		if len(jobs) > 0 || wait == 0 {
			return jobs, nil
		}
		poll := time.NewTimer(time.Second)
		select {
		case <-ctx.Done():
			poll.Stop()
			return jobs, nil
		case <-deadline.C:
			poll.Stop()
			return jobs, nil
		case <-ready:
		case <-poll.C:
		}
		poll.Stop()
	}
}

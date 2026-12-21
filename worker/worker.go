// Package worker runs Orvex service tasks in a separate process over gRPC.
//
//	conn, _ := grpc.NewClient("orvex.example.com:443",
//		grpc.WithTransportCredentials(credentials.NewTLS(nil)),
//		grpc.WithPerRPCCredentials(worker.Bearer(token)))
//	err := worker.Run(ctx, workerpb.NewWorkerClient(conn), worker.Options{Tenant: "acme", Worker: "pay"}, handle)
package worker

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// Handler does the work for one job and returns its output. The context is
// cancelled when the lease is lost, not when Run stops. Make side effects idempotent with
// job.IdempotencyKey: a crash after the effect and before CompleteJob runs
// the job again.
type Handler func(ctx context.Context, job *workerpb.Job) (map[string]any, error)

// Error is a BPMN error: an outcome the model handles with an error event,
// such as a refused card. Return it from a Handler, or wrap it, to leave the
// step by that event at once. Any other error is a failure and is retried.
type Error struct {
	Code, Message string
	// Output holds variables the error event may keep.
	Output map[string]any
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

type Options struct {
	Tenant, Worker string
	// Concurrency is the most jobs handled at once. Default 1, at most 32.
	// A job waiting in Gate for a person's decision does not count.
	Concurrency int
	// Wait is the long-poll duration of each ActivateJobs call. Default 30s.
	Wait time.Duration
	// Lease is how long each job stays claimed between heartbeats, in whole
	// seconds from 5s to 1h. Default 30s.
	Lease time.Duration
	// Heartbeat is the lease renewal interval. Default a third of Lease.
	Heartbeat time.Duration
	// Logf reports transient errors. Default: none.
	Logf func(format string, args ...any)
}

// Run activates and handles jobs until ctx is cancelled, then lets the jobs
// in progress finish and report. It retries unavailable servers with backoff and returns
// on errors that a retry cannot fix, such as a rejected token.
func Run(ctx context.Context, c workerpb.WorkerClient, o Options, h Handler) error {
	if o.Concurrency <= 0 {
		o.Concurrency = 1
	}
	o.Concurrency = min(o.Concurrency, 32)
	if o.Wait <= 0 {
		o.Wait = 30 * time.Second
	}
	if o.Lease <= 0 {
		o.Lease = 30 * time.Second
	}
	if o.Heartbeat <= 0 {
		o.Heartbeat = o.Lease / 3
	}
	if o.Logf == nil {
		o.Logf = func(string, ...any) {}
	}
	slots := make(chan struct{}, o.Concurrency)
	var running sync.WaitGroup
	defer running.Wait()
	backoff := time.Duration(0)
	for ctx.Err() == nil {
		// Ask only for as many jobs as there are free slots.
		slots <- struct{}{}
		free := 1
		for free < o.Concurrency {
			select {
			case slots <- struct{}{}:
				free++
				continue
			default:
			}
			break
		}
		poll, cancel := context.WithTimeout(ctx, o.Wait+10*time.Second)
		res, err := c.ActivateJobs(poll, &workerpb.ActivateJobsRequest{
			Tenant: o.Tenant, Worker: o.Worker, MaxJobs: int32(free), WaitSeconds: int32(o.Wait / time.Second),
			LeaseSeconds: int32(o.Lease / time.Second),
		})
		cancel()
		jobs := res.GetJobs()
		for range free - len(jobs) {
			<-slots
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if !transient(err) {
				return err
			}
			backoff = min(max(2*backoff, 500*time.Millisecond), 30*time.Second)
			o.Logf("orvex worker %s: activate: %v; retrying in %s", o.Worker, err, backoff)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(backoff):
			}
			continue
		}
		backoff = 0
		for _, j := range jobs {
			running.Add(1)
			go func() {
				defer running.Done()
				// A job waiting for an approval gives its slot back early.
				release := sync.OnceFunc(func() { <-slots })
				defer release()
				handle(ctx, c, o, h, j, release)
			}()
		}
	}
	return nil
}

func transient(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Aborted, codes.Internal, codes.Unknown:
		return true
	}
	return false
}

func handle(ctx context.Context, c workerpb.WorkerClient, o Options, h Handler, j *workerpb.Job, release func()) {
	key := &workerpb.JobKey{Tenant: o.Tenant, InstanceId: j.InstanceId, Step: j.Step, Revision: j.Revision, Lease: j.Lease}
	// Shutdown drains: only a lost lease cancels the handler.
	work, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(o.Heartbeat)
		defer t.Stop()
		for {
			select {
			case <-work.Done():
				return
			case <-t.C:
				if _, err := c.Heartbeat(work, &workerpb.HeartbeatRequest{Job: key}); err != nil && work.Err() == nil {
					o.Logf("orvex worker %s: heartbeat %s/%s: %v", o.Worker, j.InstanceId, j.Step, err)
					// A lost lease cannot come back: stop the handler.
					if status.Code(err) == codes.Aborted {
						cancel()
						return
					}
				}
			}
		}
	}()
	// Activities reported with Start are flushed in the background and
	// once more before the job is completed or failed.
	r := &reporter{c: c, key: key, logf: o.Logf, lost: cancel, release: release}
	halt, flushed := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(flushed)
		runReporter(work, r, 500*time.Millisecond, halt)
	}()
	out, err := h(context.WithValue(work, reporterKey{}, r), j)
	close(halt)
	<-flushed
	// A parked job was released: there is nothing to complete or fail.
	lost := work.Err() != nil || errors.Is(err, ErrParked)
	cancel()
	<-done
	if lost {
		return
	}
	report, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer stop()
	var business *Error
	if errors.As(err, &business) {
		var s *structpb.Struct
		if s, err = structpb.NewStruct(business.Output); err == nil {
			_, err = c.ThrowError(report, &workerpb.ThrowErrorRequest{Job: key, Code: business.Code, Message: business.Message, Output: s})
		}
	} else if err != nil {
		_, err = c.FailJob(report, &workerpb.FailJobRequest{Job: key, Reason: err.Error()})
	} else {
		var s *structpb.Struct
		if s, err = structpb.NewStruct(out); err == nil {
			_, err = c.CompleteJob(report, &workerpb.CompleteJobRequest{Job: key, Output: s})
		}
	}
	if err != nil {
		o.Logf("orvex worker %s: report %s/%s: %v", o.Worker, j.InstanceId, j.Step, err)
	}
}

// Bearer sends a token with each call. It requires a TLS connection.
type Bearer string

func (b Bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	if b == "" {
		return nil, errors.New("empty token")
	}
	return map[string]string{"authorization": "Bearer " + string(b)}, nil
}
func (Bearer) RequireTransportSecurity() bool { return true }

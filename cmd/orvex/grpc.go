package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/api/workerpb"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// workerServer exposes the job lease API to workers in other processes.
// It calls the same engine methods as the HTTP routes.
type workerServer struct {
	workerpb.UnimplementedWorkerServer
	e    *engine.Engine
	auth authenticate
}

func serveWorkers(ctx context.Context, e *engine.Engine, auth authenticate) (func(), error) {
	addr := os.Getenv("ORVEX_GRPC_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8789"
	}
	if addr == "off" {
		return func() {}, nil
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := workerGRPC(e, auth)
	go s.Serve(l)
	return s.GracefulStop, nil
}

func workerGRPC(e *engine.Engine, auth authenticate) *grpc.Server {
	// Leave room for a 4 MiB output in the request.
	s := grpc.NewServer(grpc.MaxRecvMsgSize(5 << 20))
	workerpb.RegisterWorkerServer(s, &workerServer{e: e, auth: auth})
	return s
}

// authorize mirrors identify and access for the HTTP API: a bearer token for
// the tenant, or a platform admin, with the worker or admin role.
func (w *workerServer) authorize(ctx context.Context, tenant string) (context.Context, error) {
	if tenant == "" {
		return nil, status.Error(codes.InvalidArgument, "tenant required")
	}
	user, platform, err := w.identity(ctx)
	if err != nil {
		return nil, err
	}
	if platform {
		user.Roles = []string{"admin"}
	} else if user.Tenant != tenant {
		return nil, status.Error(codes.PermissionDenied, "forbidden")
	}
	// Access also rejects unknown and locked tenants and disabled members.
	roles, _, err := w.e.Access(ctx, tenant, user.Subject, user.Roles, user.Groups)
	if err != nil || !slices.Contains(roles, "worker") && !slices.Contains(roles, "admin") {
		return nil, status.Error(codes.PermissionDenied, "forbidden")
	}
	return engine.WithActor(ctx, user.Subject), nil
}

// identity reads the bearer token. Development mode acts as a platform admin.
func (w *workerServer) identity(ctx context.Context) (identity, bool, error) {
	if w.auth == nil {
		return identity{Subject: "dev"}, true, nil
	}
	md, _ := metadata.FromIncomingContext(ctx)
	var raw string
	if v := md.Get("authorization"); len(v) == 1 {
		raw, _ = strings.CutPrefix(v[0], "Bearer ")
	}
	if raw == "" {
		return identity{}, false, status.Error(codes.Unauthenticated, "bearer token required")
	}
	user, key, err := apiKey(ctx, w.e, raw)
	if !key {
		user, err = w.auth(ctx, raw)
	}
	if err != nil || user.Subject == "" {
		return identity{}, false, status.Error(codes.Unauthenticated, "invalid token")
	}
	return user, !key && slices.Contains(strings.Split(os.Getenv("ORVEX_PLATFORM_ADMINS"), ","), user.Subject), nil
}

// grpcError maps engine errors to the codes the HTTP API maps to statuses.
func grpcError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return status.FromContextError(err).Err()
	case errors.Is(err, engine.ErrLocked):
		return status.Error(codes.PermissionDenied, err.Error())
	case errors.Is(err, engine.ErrLimit):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, engine.ErrConflict):
		return status.Error(codes.Aborted, err.Error())
	case errors.Is(err, pgx.ErrNoRows):
		return status.Error(codes.NotFound, "not found")
	}
	return status.Error(codes.InvalidArgument, err.Error())
}

func (w *workerServer) ActivateJobs(ctx context.Context, r *workerpb.ActivateJobsRequest) (*workerpb.ActivateJobsResponse, error) {
	ctx, err := w.authorize(ctx, r.Tenant)
	if err != nil {
		return nil, err
	}
	max := int(r.MaxJobs)
	if max == 0 {
		max = 1
	}
	wait := time.Duration(r.WaitSeconds) * time.Second
	// Return before the client's deadline so claimed jobs are not lost in transit.
	if d, ok := ctx.Deadline(); ok && time.Until(d)-time.Second < wait {
		wait = max0(time.Until(d) - time.Second)
	}
	claims, err := w.e.Activate(ctx, r.Tenant, r.Worker, max, wait, time.Duration(r.LeaseSeconds)*time.Second)
	if err != nil {
		return nil, grpcError(err)
	}
	out := &workerpb.ActivateJobsResponse{}
	for _, c := range claims {
		j, err := job(r.Tenant, c)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
		out.Jobs = append(out.Jobs, j)
	}
	return out, nil
}

func max0(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	return d
}

func job(tenant string, c engine.Claim) (*workerpb.Job, error) {
	vars, err := toStruct(c.Variables)
	if err != nil {
		return nil, err
	}
	key := jobKey(tenant, c)
	return &workerpb.Job{
		InstanceId: c.ID, Step: c.Step, Revision: c.Revision, Lease: c.Lease,
		Expires: timestamppb.New(c.Expires), Worker: c.Worker,
		Process: c.Process, Version: c.Version, BusinessKey: c.BusinessKey,
		Variables: vars, Failures: int32(c.Failures), MaxAttempts: int32(attempts(c.MaxAttempts)),
		IdempotencyKey: key,
	}, nil
}

// attempts reports the default the engine applies on the first failure.
func attempts(n int) int {
	if n == 0 {
		return 3
	}
	return n
}

func command(k *workerpb.JobKey) (engine.Command, error) {
	if k == nil || k.InstanceId == "" || k.Step == "" || k.Lease == "" {
		return engine.Command{}, status.Error(codes.InvalidArgument, "job with instance_id, step, revision and lease required")
	}
	return engine.Command{Step: k.Step, Revision: k.Revision, Lease: k.Lease}, nil
}

func (w *workerServer) Heartbeat(ctx context.Context, r *workerpb.HeartbeatRequest) (*workerpb.HeartbeatResponse, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	expires, err := w.e.Heartbeat(ctx, r.Job.Tenant, r.Job.InstanceId, c)
	if err != nil {
		return nil, grpcError(err)
	}
	return &workerpb.HeartbeatResponse{Expires: timestamppb.New(expires)}, nil
}

func (w *workerServer) CompleteJob(ctx context.Context, r *workerpb.CompleteJobRequest) (*workerpb.JobResult, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	if c.Output, err = fromStruct(r.Output); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	i, err := w.e.Complete(ctx, r.Job.Tenant, r.Job.InstanceId, c)
	return result(i, err)
}

func (w *workerServer) FailJob(ctx context.Context, r *workerpb.FailJobRequest) (*workerpb.JobResult, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	c.Reason = r.Reason
	i, err := w.e.Fail(ctx, r.Job.Tenant, r.Job.InstanceId, c)
	return result(i, err)
}

func (w *workerServer) ThrowError(ctx context.Context, r *workerpb.ThrowErrorRequest) (*workerpb.JobResult, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	c.ErrorCode, c.ErrorMessage = r.Code, r.Message
	if c.Output, err = fromStruct(r.Output); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	i, err := w.e.ThrowError(ctx, r.Job.Tenant, r.Job.InstanceId, c)
	return result(i, err)
}

func (w *workerServer) ReportActivity(ctx context.Context, r *workerpb.ReportActivityRequest) (*workerpb.ReportActivityResponse, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	acts := make([]engine.Activity, len(r.Activities))
	for n, a := range r.Activities {
		if acts[n], err = activity(a); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	accepted, err := w.e.ReportActivity(ctx, r.Job.Tenant, r.Job.InstanceId, c, acts)
	if err != nil {
		return nil, grpcError(err)
	}
	return &workerpb.ReportActivityResponse{Accepted: int32(accepted)}, nil
}

func (w *workerServer) RequestAction(ctx context.Context, r *workerpb.RequestActionRequest) (*workerpb.ActionResult, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	args, err := fromStruct(r.Args)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	a, err := w.e.RequestAction(ctx, r.Job.Tenant, r.Job.InstanceId, c, engine.ActionRequest{Key: r.Key, Tool: r.Tool, Args: args, Activity: r.Activity})
	return actionResult(a, err)
}

func (w *workerServer) WaitAction(ctx context.Context, r *workerpb.WaitActionRequest) (*workerpb.ActionResult, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	wait := time.Duration(r.WaitSeconds) * time.Second
	// Answer before the client's deadline.
	if d, ok := ctx.Deadline(); ok && time.Until(d)-time.Second < wait {
		wait = max0(time.Until(d) - time.Second)
	}
	a, err := w.e.WaitAction(ctx, r.Job.Tenant, r.Job.InstanceId, c, r.Key, wait)
	return actionResult(a, err)
}

func (w *workerServer) ParkJob(ctx context.Context, r *workerpb.ParkJobRequest) (*workerpb.ParkJobResponse, error) {
	c, err := command(r.Job)
	if err != nil {
		return nil, err
	}
	ctx, err = w.authorize(ctx, r.Job.Tenant)
	if err != nil {
		return nil, err
	}
	if err := w.e.ParkJob(ctx, r.Job.Tenant, r.Job.InstanceId, c, r.Key); err != nil {
		return nil, grpcError(err)
	}
	return &workerpb.ParkJobResponse{}, nil
}

func actionResult(a engine.Action, err error) (*workerpb.ActionResult, error) {
	if err != nil {
		return nil, grpcError(err)
	}
	return &workerpb.ActionResult{Key: a.Key, Status: a.Status, Reason: a.Reason, Rule: int32(a.Rule),
		CandidateGroups: a.CandidateGroups, CandidateUsers: a.CandidateUsers, Decider: a.Decider, Note: a.Note}, nil
}

func activity(a *workerpb.Activity) (engine.Activity, error) {
	out := engine.Activity{ID: a.Id, Parent: a.Parent, Kind: a.Kind, Name: a.Name, Status: a.Status,
		InputTokens: a.InputTokens, OutputTokens: a.OutputTokens, CostMicros: a.CostMicros, Error: a.Error}
	if a.Started != nil {
		out.Started = a.Started.AsTime()
	}
	if a.Finished != nil {
		f := a.Finished.AsTime()
		out.Finished = &f
	}
	var err error
	if out.Attributes, err = fromStruct(a.Attributes); err != nil {
		return out, fmt.Errorf("%s attributes: %w", a.Id, err)
	}
	if a.Input != nil {
		out.Input = a.Input.AsInterface()
	}
	if a.Output != nil {
		out.Output = a.Output.AsInterface()
	}
	return out, nil
}

func result(i engine.Instance, err error) (*workerpb.JobResult, error) {
	if err != nil {
		return nil, grpcError(err)
	}
	return &workerpb.JobResult{InstanceId: i.ID, Revision: i.Revision, Status: i.Status}, nil
}

// toStruct sends variables through JSON, so int64 values become numbers.
func toStruct(v map[string]any) (*structpb.Struct, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	s := &structpb.Struct{}
	if v == nil {
		return s, nil
	}
	return s, protojson.Unmarshal(raw, s)
}

// fromStruct decodes numbers as the HTTP API does: whole numbers become
// int64 and fractions are rejected when the engine validates the output.
func fromStruct(s *structpb.Struct) (map[string]any, error) {
	if s == nil {
		return nil, nil
	}
	raw, err := protojson.Marshal(s)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := decode(bytes.NewReader(raw), &out); err != nil {
		return nil, fmt.Errorf("output: %w", err)
	}
	return out, nil
}

func jobKey(tenant string, c engine.Claim) string {
	key := tenant + "/" + c.ID + "/" + c.Step
	if n := c.Visit(); n > 1 {
		// A step the flow looped back to is a new effect.
		key += "/" + strconv.Itoa(n)
	}
	return key
}

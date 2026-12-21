package main

import (
	"context"
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/sdk/trace"
)

//go:embed console.html
var console []byte

func tracing() (func(), error) {
	if os.Getenv("ORVEX_TRACE") != "1" {
		return func() {}, nil
	}
	exporter, err := stdouttrace.New()
	if err != nil {
		return nil, err
	}
	provider := trace.NewTracerProvider(trace.WithSyncer(exporter))
	otel.SetTracerProvider(provider)
	return func() { provider.Shutdown(context.Background()) }, nil
}

type activatedJob struct {
	engine.Claim
	IdempotencyKey string
}

func operations(g *gin.RouterGroup, e *engine.Engine) {
	g.POST("/jobs/claim", role("worker"), post(func(ctx context.Context, t, _ string, r struct{ Worker string }) (engine.Claim, error) {
		return e.Claim(ctx, t, r.Worker)
	}))
	// Long-poll variant for workers without gRPC. The HTTP write timeout is
	// 20 seconds, so the wait stops at 15.
	g.POST("/jobs/activate", role("worker"), post(func(ctx context.Context, t, _ string, r struct {
		Worker                             string
		MaxJobs, WaitSeconds, LeaseSeconds int
	}) ([]activatedJob, error) {
		if r.MaxJobs == 0 {
			r.MaxJobs = 1
		}
		if r.WaitSeconds < 0 || r.WaitSeconds > 15 {
			return nil, fmt.Errorf("waitSeconds must be between 0 and 15")
		}
		claims, err := e.Activate(ctx, t, r.Worker, r.MaxJobs, time.Duration(r.WaitSeconds)*time.Second, time.Duration(r.LeaseSeconds)*time.Second)
		jobs := make([]activatedJob, 0, len(claims))
		for _, c := range claims {
			jobs = append(jobs, activatedJob{c, jobKey(t, c)})
		}
		return jobs, err
	}))
	g.POST("/instances/:id/heartbeat", role("worker"), post(e.Heartbeat))
	g.POST("/instances/:id/error", role("worker"), post(func(ctx context.Context, t, id string, c engine.Command) (engine.Instance, error) {
		return e.ThrowError(ctx, t, id, c)
	}))
	g.POST("/instances/:id/fail", role("worker"), post(func(ctx context.Context, t, id string, c engine.Command) (engine.Instance, error) {
		v, err := e.Fail(ctx, t, id, c)
		return engine.Instance{ID: v.ID, Revision: v.Revision, Status: v.Status, Step: v.Step}, err
	}))
	g.POST("/instances/:id/activities", role("worker"), post(func(ctx context.Context, t, id string, r struct {
		engine.Command
		Activities []engine.Activity
	}) (struct{ Accepted int }, error) {
		n, err := e.ReportActivity(ctx, t, id, r.Command, r.Activities)
		return struct{ Accepted int }{n}, err
	}))
	// Action gate: workers ask, candidates decide.
	g.POST("/instances/:id/actions", role("worker"), post(func(ctx context.Context, t, id string, r struct {
		engine.Command
		engine.ActionRequest
	}) (engine.Action, error) {
		return e.RequestAction(ctx, t, id, r.Command, r.ActionRequest)
	}))
	g.POST("/instances/:id/actions/wait", role("worker"), post(func(ctx context.Context, t, id string, r struct {
		engine.Command
		Key         string
		WaitSeconds int
	}) (engine.Action, error) {
		return e.WaitAction(ctx, t, id, r.Command, r.Key, time.Duration(r.WaitSeconds)*time.Second)
	}))
	g.POST("/instances/:id/actions/park", role("worker"), post(func(ctx context.Context, t, id string, r struct {
		engine.Command
		Key string
	}) (struct{ Parked bool }, error) {
		return struct{ Parked bool }{true}, e.ParkJob(ctx, t, id, r.Command, r.Key)
	}))
	g.GET("/instances/:id/actions", role("operator"), func(c *gin.Context) {
		v, err := e.InstanceActions(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	g.GET("/actions", role("approver"), func(c *gin.Context) {
		v, err := e.PendingActions(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	g.POST("/instances/:id/actions/:step/:key", role("approver"), func(c *gin.Context) {
		var d engine.ActionDecision
		if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10), &d); err != nil {
			respond(c, nil, err)
			return
		}
		v, err := e.DecideAction(c.Request.Context(), c.Param("tenant"), c.Param("id"), c.Param("step"), c.Param("key"), d)
		respond(c, v, err)
	})
	g.GET("/instances/:id/budget", role("operator"), func(c *gin.Context) {
		v, err := e.Budgets(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	g.GET("/instances/:id/activities", role("operator"), func(c *gin.Context) {
		after, _ := strconv.ParseInt(c.Query("after"), 10, 64)
		v, err := e.Activities(c.Request.Context(), c.Param("tenant"), c.Param("id"), after)
		respond(c, v, err)
	})
	g.POST("/instances/:id/resolve", role("operator"), post(e.Resolve))
	g.GET("/instances/:id/replay", role("operator"), func(c *gin.Context) {
		n, err := e.Replay(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, gin.H{"verified": n}, err)
	})
	g.GET("/events", role("publisher"), func(c *gin.Context) {
		events, err := e.Events(c.Request.Context(), c.Param("tenant"))
		respond(c, events, err)
	})
	g.POST("/events/:event/ack", role("publisher"), func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("event"), 10, 64)
		if err != nil {
			respond(c, nil, err)
			return
		}
		ok, err := e.Ack(c.Request.Context(), c.Param("tenant"), id)
		respond(c, ok, err)
	})
}

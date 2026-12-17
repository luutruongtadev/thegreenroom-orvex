package main

import (
	"context"
	_ "embed"
	"os"
	"strconv"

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

func operations(g *gin.RouterGroup, e *engine.Engine) {
	g.POST("/jobs/claim", role("worker"), post(func(ctx context.Context, t, _ string, r struct{ Worker string }) (engine.Claim, error) {
		return e.Claim(ctx, t, r.Worker)
	}))
	g.POST("/instances/:id/heartbeat", role("worker"), post(e.Heartbeat))
	g.POST("/instances/:id/fail", role("worker"), post(func(ctx context.Context, t, id string, c engine.Command) (engine.Instance, error) {
		v, err := e.Fail(ctx, t, id, c)
		return engine.Instance{ID: v.ID, Revision: v.Revision, Status: v.Status, Step: v.Step}, err
	}))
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

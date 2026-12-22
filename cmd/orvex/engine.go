package main

import (
	"context"
	_ "embed"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/aiworker"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/llm"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/otlp"
)

func serveEngine() error {
	stop, err := tracing()
	if err != nil {
		return err
	}
	defer stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	auth, err := authentication(ctx)
	if err != nil {
		return err
	}
	var policies map[string]engine.Policy
	if raw := os.Getenv("ORVEX_POLICIES"); raw != "" {
		if err := decode(strings.NewReader(raw), &policies); err != nil {
			return err
		}
	}
	e, err := engine.OpenWithPolicies(ctx, os.Getenv("DATABASE_URL"), policies)
	if err != nil {
		return err
	}
	defer e.Close()
	if id := os.Getenv("ORVEX_DEV_TENANT"); id != "" && auth == nil {
		if _, err := e.SaveTenant(ctx, engine.Tenant{ID: id, Name: id}, true); err != nil && !errors.Is(err, engine.ErrConflict) {
			return err
		}
	}
	if auth == nil && os.Getenv("ORVEX_NO_DEMO") != "1" {
		if err := e.SeedDemo(ctx); err != nil {
			return err
		}
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := e.Tick(ctx); err != nil {
					log.Print(err)
				}
			}
		}
	}()
	exporter, err := otlp.FromEnv()
	if err != nil {
		return err
	}
	if exporter != nil {
		go exporter.Run(ctx, e)
	}
	models, err := llm.Load()
	if err != nil {
		return err
	}
	if models != nil {
		n := 0
		if raw := os.Getenv("ORVEX_AI_CONCURRENCY"); raw != "" {
			if n, err = strconv.Atoi(raw); err != nil || n < 1 || n > 256 {
				return errors.New("ORVEX_AI_CONCURRENCY must be 1–256")
			}
		}
		go aiworker.Runner{Engine: e, Models: models, Concurrency: n}.Run(ctx)
	}
	addr := os.Getenv("ORVEX_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8788"
	}
	stopWorkers, err := serveWorkers(ctx, e, auth)
	if err != nil {
		return err
	}
	defer stopWorkers()
	server := http.Server{Addr: addr, Handler: engineRouter(e, auth, models), ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second}
	return server.ListenAndServe()
}

func respond(c *gin.Context, v any, err error) {
	if err == nil {
		c.JSON(200, v)
		return
	}
	code := 400
	switch {
	case errors.Is(err, engine.ErrLocked):
		code = 403
	case errors.Is(err, engine.ErrLimit):
		code = 429
	case errors.Is(err, engine.ErrConflict), errors.Is(err, engine.ErrDuplicateMessage):
		code = 409
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, engine.ErrNoSubscription):
		code = 404
	}
	c.JSON(code, gin.H{"error": err.Error()})
}

func post[T, R any](fn func(context.Context, string, string, T) (R, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input T
		if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &input); err != nil {
			respond(c, nil, err)
			return
		}
		v, err := fn(c.Request.Context(), c.Param("tenant"), c.Param("id"), input)
		respond(c, v, err)
	}
}

//go:embed embed.js
var sdk []byte

//go:embed workspace.html
var workspace []byte

//go:embed monitor.js
var monitor []byte

func engineRouter(e *engine.Engine, auth authenticate, models ...*llm.Gateway) *gin.Engine {
	router := gin.New()
	router.Use(gin.Recovery())
	registry := router.Group("/api/v1/tenants", identify(auth, e))
	tenantRoutes(registry, e)
	g := registry.Group("/:tenant", access(e))
	releaseRoutes(router, g, e)
	debugRoutes(g, e)
	deliveryRoutes(g, e)
	router.GET("/embed.js", func(c *gin.Context) { c.Data(200, "text/javascript; charset=utf-8", sdk) })
	router.GET("/monitor.js", func(c *gin.Context) { c.Data(200, "text/javascript; charset=utf-8", monitor) })
	for _, path := range []string{"/legacy"} {
		router.GET(path, func(c *gin.Context) { c.Data(200, "text/html; charset=utf-8", workspace) })
	}
	for _, path := range []string{"/designer", "/studio"} {
		router.GET(path, func(c *gin.Context) { c.Redirect(307, "/modeler?"+c.Request.URL.Query().Encode()) })
	}
	// The aliases AI tasks may name, without where they lead.
	g.GET("/models", role("designer"), func(c *gin.Context) {
		options := []llm.Option{}
		if len(models) > 0 && models[0] != nil {
			options = models[0].Options(c.Param("tenant"))
		}
		respond(c, options, nil)
	})
	g.GET("/definitions", role("designer"), func(c *gin.Context) {
		v, err := e.Versions(c.Request.Context(), c.Param("tenant"), c.Query("process"))
		respond(c, v, err)
	})
	g.GET("/definitions/:version", role("designer"), func(c *gin.Context) {
		version, err := strconv.ParseInt(c.Param("version"), 10, 64)
		if err != nil {
			respond(c, nil, err)
			return
		}
		v, err := e.Definition(c.Request.Context(), c.Param("tenant"), version)
		respond(c, v, err)
	})
	g.POST("/definitions", role("designer"), post(func(ctx context.Context, t, _ string, d engine.Definition) (engine.Deployment, error) {
		return e.Deploy(ctx, t, d)
	}))
	g.POST("/instances", role("starter"), post(func(ctx context.Context, t, _ string, r engine.StartRequest) (engine.Instance, error) {
		return e.Start(ctx, t, r)
	}))
	g.POST("/instances/:id/complete", func(c *gin.Context) {
		var input engine.Command
		if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &input); err != nil {
			respond(c, nil, err)
			return
		}
		required := "approver"
		if input.Lease != "" {
			required = "worker"
		}
		if !allowed(c, required) {
			deny(c)
			return
		}
		v, err := e.Complete(c.Request.Context(), c.Param("tenant"), c.Param("id"), input)
		respond(c, redact(c, v), err)
	})
	// Claim, release and reassign a user task. Operators supervise every task.
	for action, fn := range map[string]func(context.Context, string, string, engine.Command) (engine.Instance, error){
		"claim": e.ClaimTask, "unclaim": e.ReleaseTask, "assign": e.AssignTask,
	} {
		g.POST("/instances/:id/"+action, func(c *gin.Context) {
			if !allowed(c, "approver") && !allowed(c, "operator") {
				deny(c)
				return
			}
			var input engine.Command
			if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10), &input); err != nil {
				respond(c, nil, err)
				return
			}
			ctx := c.Request.Context()
			if allowed(c, "operator") {
				ctx = engine.WithSupervisor(ctx)
			}
			v, err := fn(ctx, c.Param("tenant"), c.Param("id"), engine.Command{Step: input.Step, Revision: input.Revision, Assignee: input.Assignee})
			respond(c, redact(c, v), err)
		})
	}
	// Publishers resume message waits, or buffer the message with a
	// timeToLive. The response omits process data.
	g.POST("/messages", role("publisher"), func(c *gin.Context) {
		var m engine.Message
		if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &m); err != nil {
			respond(c, nil, err)
			return
		}
		p, err := e.PublishMessage(c.Request.Context(), c.Param("tenant"), m)
		if err != nil {
			respond(c, nil, err)
			return
		}
		if p.Buffered {
			c.JSON(202, gin.H{"Buffered": true, "Expires": p.Expires})
			return
		}
		i := p.Instance
		respond(c, gin.H{"ID": i.ID, "BusinessKey": i.BusinessKey, "Process": i.Process, "Version": i.Version, "Revision": i.Revision, "Status": i.Status}, nil)
	})
	// A signal reaches every instance waiting for its name.
	g.POST("/signals", role("publisher"), func(c *gin.Context) {
		var s engine.Signal
		if err := decode(http.MaxBytesReader(c.Writer, c.Request.Body, 4<<20), &s); err != nil {
			respond(c, nil, err)
			return
		}
		n, err := e.Broadcast(c.Request.Context(), c.Param("tenant"), s)
		respond(c, gin.H{"Received": n}, err)
	})
	g.GET("/signals", role("operator"), func(c *gin.Context) {
		v, err := e.Signals(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	g.GET("/schedules", role("operator"), func(c *gin.Context) {
		v, err := e.Schedules(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	g.GET("/messages", role("operator"), func(c *gin.Context) {
		v, err := e.Messages(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	g.GET("/me", func(c *gin.Context) {
		subject, groups := engine.Caller(c.Request.Context())
		roles, _ := c.Get("roles")
		respond(c, gin.H{"Subject": subject, "Roles": roles, "Groups": groups, "Supervisor": allowed(c, "operator")}, nil)
	})
	g.POST("/instances/:id/cancel", role("operator"), post(func(ctx context.Context, t, id string, c struct{ Revision int64 }) (engine.Instance, error) {
		return e.Cancel(ctx, t, id, c.Revision)
	}))
	g.GET("/instances/:id", role("operator"), func(c *gin.Context) {
		v, err := e.Get(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	g.GET("/instances/:id/history", role("operator"), func(c *gin.Context) {
		v, err := e.History(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	g.GET("/tasks", func(c *gin.Context) {
		if !allowed(c, "operator") && !(allowed(c, "approver") && c.DefaultQuery("status", "human") == "human") {
			deny(c)
			return
		}
		v, err := e.Pending(c.Request.Context(), c.Param("tenant"), c.DefaultQuery("status", "human"), c.Query("worker"))
		respond(c, v, err)
	})
	g.GET("/instances/:id/diagram", func(c *gin.Context) {
		operator := allowed(c, "operator")
		if !operator && !allowed(c, "approver") {
			deny(c)
			return
		}
		v, err := e.Diagram(c.Request.Context(), c.Param("tenant"), c.Param("id"), !operator, c.Query("step"))
		respond(c, v, err)
	})
	operations(g, e)
	otlpRoutes(g, e)
	operate(router, g, e)
	keyRoutes(g, e)
	router.GET("/admin", func(c *gin.Context) { c.Data(200, "text/html; charset=utf-8", console) })
	return router
}

// redact hides process data from approvers, who only see their task view.
func redact(c *gin.Context, v engine.Instance) engine.Instance {
	if !allowed(c, "operator") {
		v.Branches = nil
		v.Variables = nil
		v.Waits = nil
		v.Repeats, v.Raised = nil, nil
		v.Input = nil
		v.Form = nil
		v.Assignee = ""
		v.CandidateGroups, v.CandidateUsers = nil, nil
	}
	return v
}

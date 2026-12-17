package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func serveEngine() error {
	stop, err := tracing()
	if err != nil {
		return err
	}
	defer stop()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e, err := engine.Open(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer e.Close()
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
	addr := os.Getenv("ORVEX_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8788"
	}
	server := http.Server{Addr: addr, Handler: engineRouter(e), ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second}
	return server.ListenAndServe()
}

func respond(c *gin.Context, v any, err error) {
	if err == nil {
		c.JSON(200, v)
		return
	}
	code := 400
	switch {
	case errors.Is(err, engine.ErrConflict):
		code = 409
	case errors.Is(err, pgx.ErrNoRows):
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

func engineRouter(e *engine.Engine) *gin.Engine {
	router := gin.New()
	router.Use(gin.Recovery())
	g := router.Group("/api/v1/tenants/:tenant")
	g.POST("/definitions", post(func(ctx context.Context, t, _ string, d engine.Definition) (engine.Deployment, error) {
		return e.Deploy(ctx, t, d)
	}))
	g.POST("/instances", post(func(ctx context.Context, t, _ string, r engine.StartRequest) (engine.Instance, error) {
		return e.Start(ctx, t, r)
	}))
	g.POST("/instances/:id/complete", post(e.Complete))
	g.POST("/instances/:id/cancel", post(func(ctx context.Context, t, id string, c struct{ Revision int64 }) (engine.Instance, error) {
		return e.Cancel(ctx, t, id, c.Revision)
	}))
	g.GET("/instances/:id", func(c *gin.Context) {
		v, err := e.Get(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	g.GET("/instances/:id/history", func(c *gin.Context) {
		v, err := e.History(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	g.GET("/tasks", func(c *gin.Context) {
		v, err := e.Pending(c.Request.Context(), c.Param("tenant"), c.DefaultQuery("status", "human"), c.Query("worker"))
		respond(c, v, err)
	})
	operations(g, e)
	router.GET("/", func(c *gin.Context) { c.Data(200, "text/html; charset=utf-8", console) })
	return router
}

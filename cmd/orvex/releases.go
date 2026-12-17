package main

import (
	"context"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func releaseRoutes(router *gin.Engine, g *gin.RouterGroup, e *engine.Engine) {
	router.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })
	router.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if e.Ready(ctx) != nil {
			c.String(503, "not ready")
			return
		}
		c.String(200, "ready")
	})
	g.GET("/releases", func(c *gin.Context) {
		if !allowed(c, "designer") && !allowed(c, "operator") {
			deny(c)
			return
		}
		rows, err := e.Releases(c.Request.Context(), c.Param("tenant"), c.Query("process"))
		respond(c, rows, err)
	})
	g.POST("/releases/:env", func(c *gin.Context) {
		env := c.Param("env")
		required := "admin"
		if env == "dev" {
			required = "designer"
		}
		if !allowed(c, required) {
			deny(c)
			return
		}
		post(func(ctx context.Context, t, _ string, r engine.ReleaseRequest) (engine.Release, error) {
			return e.Publish(ctx, t, env, r)
		})(c)
	})
	g.POST("/releases/:env/start", role("starter"), func(c *gin.Context) {
		post(func(ctx context.Context, t, _ string, r engine.ReleaseStart) (engine.Instance, error) {
			return e.StartReleased(ctx, t, c.Param("env"), r)
		})(c)
	})
}

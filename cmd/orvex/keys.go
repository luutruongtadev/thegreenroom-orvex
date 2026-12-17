package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

// keyRoutes lets tenant admins manage API keys for machine clients.
func keyRoutes(g *gin.RouterGroup, e *engine.Engine) {
	g.GET("/keys", role("admin"), func(c *gin.Context) {
		v, err := e.Keys(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	g.POST("/keys", role("admin"), post(func(ctx context.Context, t, _ string, r struct {
		Name  string
		Roles []string
	}) (gin.H, error) {
		k, secret, err := e.CreateKey(ctx, t, r.Name, r.Roles)
		return gin.H{"Key": k, "Secret": secret}, err
	}))
	g.DELETE("/keys/:id", role("admin"), func(c *gin.Context) {
		respond(c, gin.H{"Revoked": c.Param("id")}, e.RevokeKey(c.Request.Context(), c.Param("tenant"), c.Param("id")))
	})
}

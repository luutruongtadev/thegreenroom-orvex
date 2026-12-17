package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func tenantRoutes(g *gin.RouterGroup, e *engine.Engine) {
	g.GET("", func(c *gin.Context) {
		only := ""
		if !c.GetBool("platform") {
			user := c.MustGet("identity").(identity)
			only = user.Tenant
			if only == "" {
				deny(c)
				return
			}
			roles, err := e.Roles(c.Request.Context(), only, user.Subject, user.Roles)
			if err != nil || len(roles) == 0 {
				deny(c)
				return
			}
		}
		list, err := e.Tenants(c.Request.Context(), only)
		respond(c, gin.H{"Tenants": list, "Manage": c.GetBool("platform")}, err)
	})
	admin := g.Group("", func(c *gin.Context) {
		if !c.GetBool("platform") {
			deny(c)
		}
	})
	admin.POST("", post(func(ctx context.Context, _, _ string, t engine.Tenant) (engine.Tenant, error) {
		return e.SaveTenant(ctx, t, true)
	}))
	admin.PUT("/:tenant", post(func(ctx context.Context, id, _ string, t engine.Tenant) (engine.Tenant, error) {
		t.ID = id
		return e.SaveTenant(ctx, t, false)
	}))
	admin.GET("/:tenant/members", func(c *gin.Context) {
		v, err := e.Members(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	admin.PUT("/:tenant/members", post(func(ctx context.Context, id, _ string, m engine.Member) (engine.Member, error) {
		return e.SaveMember(ctx, id, m)
	}))
}

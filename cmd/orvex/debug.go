package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

func debugRoutes(g *gin.RouterGroup, e *engine.Engine) {
	op := g.Group("", role("operator"))
	op.POST("/instances/:id/fork", post(e.Fork))
	op.GET("/instances/:id/decisions", func(c *gin.Context) {
		v, err := e.DecisionLabels(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, v, err)
	})
	op.GET("/instances/:id/fixture", func(c *gin.Context) {
		f, err := e.Fixture(c.Request.Context(), c.Param("tenant"), c.Param("id"))
		respond(c, f, err)
	})
	op.GET("/metrics", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		m, err := e.Metrics(ctx, c.Param("tenant"))
		if err != nil {
			c.AbortWithStatus(503)
			return
		}
		var out strings.Builder
		for _, v := range []struct {
			name  string
			value int64
		}{
			{"active_instances", m.Active}, {"completed_instances", m.Completed}, {"incident_waits", m.Incidents}, {"available_jobs", m.Jobs}, {"expired_leases", m.Expired}, {"overdue_waits", m.Overdue}, {"pending_events", m.Pending},
		} {
			fmt.Fprintf(&out, "# TYPE orvex_%s gauge\norvex_%s %d\n", v.name, v.name, v.value)
		}
		c.Data(200, "text/plain; version=0.0.4; charset=utf-8", []byte(out.String()))
	})
}

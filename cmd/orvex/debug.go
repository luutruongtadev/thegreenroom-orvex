package main

import (
	"context"
	"fmt"
	"strconv"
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
	// Production Replay: a Verify suite built from completed instances.
	op.GET("/replay", func(c *gin.Context) {
		q := engine.ReplayQuery{Process: c.Query("process")}
		q.Version, _ = strconv.ParseInt(c.Query("version"), 10, 64)
		q.Limit, _ = strconv.Atoi(c.Query("limit"))
		if v := c.Query("since"); v != "" {
			var err error
			if q.Since, err = time.Parse(time.RFC3339, v); err != nil {
				respond(c, nil, fmt.Errorf("since must be RFC 3339"))
				return
			}
		}
		r, err := e.ProductionReplay(c.Request.Context(), c.Param("tenant"), q)
		respond(c, r, err)
	})
	// The same for agent actions: what agents asked and what the gate decided.
	op.GET("/replay/actions", func(c *gin.Context) {
		q := engine.ActionReplayQuery{Process: c.Query("process")}
		q.Version, _ = strconv.ParseInt(c.Query("version"), 10, 64)
		q.Limit, _ = strconv.Atoi(c.Query("limit"))
		if v := c.Query("since"); v != "" {
			var err error
			if q.Since, err = time.Parse(time.RFC3339, v); err != nil {
				respond(c, nil, fmt.Errorf("since must be RFC 3339"))
				return
			}
		}
		r, err := e.ProductionActionReplay(c.Request.Context(), c.Param("tenant"), q)
		respond(c, r, err)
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

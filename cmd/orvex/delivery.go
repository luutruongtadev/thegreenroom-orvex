package main

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

type startCommand struct {
	engine.StartRequest
	IdempotencyKey string
}

func deliveryRoutes(g *gin.RouterGroup, e *engine.Engine) {
	g.POST("/commands/start", role("starter"), post(func(ctx context.Context, t, _ string, r startCommand) (gin.H, error) {
		id, err := e.StartOnce(ctx, t, r.IdempotencyKey, r.StartRequest)
		return gin.H{"id": id}, err
	}))
}

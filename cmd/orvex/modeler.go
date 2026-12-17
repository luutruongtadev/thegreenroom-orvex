package main

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

type testExpression struct {
	Language, Source string
	Types            map[string]string
	Variables        map[string]any
}

func modelerAPI(group *gin.RouterGroup, e *engine.Engine) {
	g := group.Group("/modeler", role("designer"))
	g.POST("/verify", verifyHTTP)
	g.POST("/preview", post(func(ctx context.Context, t, _ string, d engine.Definition) (any, error) {
		return workflow.Compile(strings.NewReader(d.Source), d.Format)
	}))
	g.POST("/validate", post(func(ctx context.Context, t, _ string, d engine.Definition) (string, error) {
		return e.Validate(t, d)
	}))
	g.POST("/native", post(func(ctx context.Context, t, _ string, d engine.Definition) (map[string]any, error) {
		graph, err := workflow.Parse(strings.NewReader(d.Source), d.Format)
		if err != nil {
			return nil, err
		}
		return workflow.Native(graph)
	}))
	g.POST("/expression", post(func(ctx context.Context, t, _ string, r testExpression) (bool, error) {
		vars, err := verify.Values(r.Variables, r.Types)
		if err != nil {
			return false, err
		}
		program, err := (expression.Compiler{}).CompileCondition(expression.Expression{Language: r.Language, Source: r.Source}, r.Types)
		if err != nil {
			return false, err
		}
		return program.Evaluate(ctx, vars)
	}))
}

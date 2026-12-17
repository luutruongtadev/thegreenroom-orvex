package main

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/expression"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/migration"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/verify"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/workflow"
)

type scopeRequest struct {
	Format, Source, Step string
	Types                map[string]string
	Decisions            []string
}

// evaluation separates compile errors, which the editor underlines, from
// runtime errors such as a missing sample value.
type evaluation struct {
	Stage  string `json:",omitempty"`
	Error  string `json:",omitempty"`
	Result *bool  `json:",omitempty"`
}

type testExpression struct {
	Language, Source string
	Types            map[string]string
	Variables        map[string]any
}

func modelerAPI(group *gin.RouterGroup, e *engine.Engine) {
	g := group.Group("/modeler", role("designer"))
	g.POST("/verify", verifyHTTP)
	g.POST("/analyze", post(func(ctx context.Context, t, _ string, in analysisRequest) (analysisResponse, error) {
		r, err := migration.Analyze(in.Source, in.Types)
		if err != nil {
			return analysisResponse{}, err
		}
		html, err := renderReport("Migration review", nil, r)
		return analysisResponse{r, html}, err
	}))
	g.POST("/preview", post(func(ctx context.Context, t, _ string, d engine.Definition) (any, error) {
		return d.Check()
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
	g.POST("/scope", post(func(ctx context.Context, t, _ string, r scopeRequest) ([]verify.Variable, error) {
		return verify.Scope(verify.Source{Format: r.Format, Source: r.Source, Decisions: r.Decisions}, r.Types, r.Step)
	}))
	g.POST("/evaluate", post(func(ctx context.Context, t, _ string, r testExpression) (evaluation, error) {
		program, err := (expression.Compiler{}).CompileCondition(expression.Expression{Language: r.Language, Source: r.Source}, r.Types)
		if err != nil {
			return evaluation{Stage: "compile", Error: err.Error()}, nil
		}
		vars, err := verify.Values(r.Variables, r.Types)
		if err != nil {
			return evaluation{Stage: "input", Error: err.Error()}, nil
		}
		result, err := program.Evaluate(ctx, vars)
		if err != nil {
			return evaluation{Stage: "evaluate", Error: err.Error()}, nil
		}
		return evaluation{Result: &result}, nil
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

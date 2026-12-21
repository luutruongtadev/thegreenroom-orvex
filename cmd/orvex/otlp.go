package main

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
	"github.com/luutruongtadev/thegreenroom-orvex/internal/otlp"
	"google.golang.org/protobuf/encoding/protowire"
)

const maxTraceBody = 8 << 20

// otlpRoutes lets agents that already trace with OpenTelemetry show up in
// the Agent tab: point their OTLP/HTTP exporter at .../otlp.
func otlpRoutes(g *gin.RouterGroup, e *engine.Engine) {
	g.POST("/otlp/v1/traces", role("worker"), func(c *gin.Context) {
		var body io.Reader = http.MaxBytesReader(c.Writer, c.Request.Body, maxTraceBody)
		if c.GetHeader("Content-Encoding") == "gzip" {
			z, err := gzip.NewReader(body)
			if err != nil {
				respond(c, nil, err)
				return
			}
			body = z
		}
		raw, err := io.ReadAll(io.LimitReader(body, maxTraceBody+1))
		if err == nil && len(raw) > maxTraceBody {
			err = fmt.Errorf("traces larger than %d bytes", maxTraceBody)
		}
		if err != nil {
			respond(c, nil, err)
			return
		}
		data, err := otlp.Decode(c.ContentType(), raw)
		if err != nil {
			respond(c, nil, err)
			return
		}
		all, rejected := otlp.Activities(data)
		why := ""
		if rejected > 0 {
			why = "spans without " + otlp.InstanceKey + ", " + otlp.StepKey + " and " + otlp.RevisionKey
		}
		for at, acts := range all {
			err := e.ImportActivities(c.Request.Context(), c.Param("tenant"), at.ID, at.Step, at.Revision, acts)
			if errors.Is(err, engine.ErrConflict) || errors.Is(err, engine.ErrLimit) {
				// Sending these again would not help: report them as OTLP does.
				rejected += len(acts)
				why = err.Error()
				continue
			}
			if err != nil {
				respond(c, nil, err)
				return
			}
		}
		if c.ContentType() == "application/x-protobuf" {
			// ExportTraceServiceResponse{partial_success{rejected_spans, error_message}}
			var reply []byte
			if rejected > 0 {
				partial := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), uint64(rejected))
				partial = protowire.AppendString(protowire.AppendTag(partial, 2, protowire.BytesType), why)
				reply = protowire.AppendBytes(protowire.AppendTag(nil, 1, protowire.BytesType), partial)
			}
			c.Data(200, "application/x-protobuf", reply)
			return
		}
		out := gin.H{}
		if rejected > 0 {
			out["partialSuccess"] = gin.H{"rejectedSpans": rejected, "errorMessage": why}
		}
		c.JSON(200, out)
	})
}

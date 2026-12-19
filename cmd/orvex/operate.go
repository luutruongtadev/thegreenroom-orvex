package main

import (
	"embed"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/luutruongtadev/thegreenroom-orvex/engine"
)

//go:embed web
var frontend embed.FS

func assets(router *gin.Engine) {
	for _, path := range []string{"/", "/inbox", "/embed", "/modeler", "/verify", "/deployments", "/erp"} {
		router.GET(path, func(c *gin.Context) {
			index, err := frontend.ReadFile("web/index.html")
			if err != nil {
				c.String(503, "Run npm ci, npm run build and rebuild Orvex.")
				return
			}
			if c.Request.URL.Path == "/modeler" || c.Query("embedded") == "1" || c.Request.URL.Path == "/erp" {
				c.Header("Content-Security-Policy", "frame-ancestors 'self'")
			}
			c.Header("Cache-Control", "no-cache")
			c.Data(200, "text/html; charset=utf-8", index)
		})
	}
	router.GET("/assets/*file", func(c *gin.Context) {
		http.ServeFileFS(c.Writer, c.Request, frontend, "web/assets"+c.Param("file"))
	})
}
func operate(router *gin.Engine, g *gin.RouterGroup, e *engine.Engine) {
	assets(router)
	modelerAPI(g, e)
	op := g.Group("/processes", role("operator"))
	g.GET("/trend", role("operator"), func(c *gin.Context) { v, err := e.Trend(c.Request.Context(), c.Param("tenant")); respond(c, v, err) })
	op.GET("", func(c *gin.Context) {
		v, err := e.Processes(c.Request.Context(), c.Param("tenant"))
		respond(c, v, err)
	})
	op.GET("/:version", func(c *gin.Context) {
		version, err := strconv.ParseInt(c.Param("version"), 10, 64)
		if err != nil {
			respond(c, nil, err)
			return
		}
		v, err := e.Overview(c.Request.Context(), c.Param("tenant"), version)
		respond(c, v, err)
	})
	op.GET("/:version/instances", func(c *gin.Context) {
		v, err := strconv.ParseInt(c.Param("version"), 10, 64)
		if err != nil {
			respond(c, nil, err)
			return
		}
		offset, err := strconv.ParseUint(c.DefaultQuery("offset", "0"), 10, 31)
		if err != nil {
			respond(c, nil, err)
			return
		}
		page, err := e.Runs(c.Request.Context(), c.Param("tenant"), v, c.Query("node"), c.Query("status"), c.Query("q"), int(offset))
		respond(c, page, err)
	})
}

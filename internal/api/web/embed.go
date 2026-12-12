package web

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	headerCacheControl = "Cache-Control"
	cacheNoCache       = "no-cache"
	contentTypeHTML    = "text/html; charset=utf-8"
)

//go:embed assets/*
var assetsFS embed.FS

func resolveWasmDir() string {
	candidates := []string{
		strings.TrimSpace(os.Getenv("GIX_WASM_DIR")),
		"bin/web",
		"/app/web",
	}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "gix.wasm")); err == nil {
			if _, err2 := os.Stat(filepath.Join(dir, "wasm_exec.js")); err2 == nil {
				return dir
			}
		}
	}
	return ""
}

// RegisterRoutes mounts the hosted Gix native Gio WebAssembly app on `/` (when compiled to bin/web/gix.wasm or /app/web/gix.wasm),
// with automatic fallback to the lightweight embedded PWA on `/lite` (or `/` when WASM hasn't been built).
func RegisterRoutes(r *gin.Engine) {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		return
	}

	serveEmbedded := func(name, contentType, cacheControl string) gin.HandlerFunc {
		data, _ := fs.ReadFile(sub, name)
		return func(c *gin.Context) {
			if cacheControl != "" {
				c.Header(headerCacheControl, cacheControl)
			}
			c.Data(http.StatusOK, contentType, data)
		}
	}

	wasmHTML, _ := fs.ReadFile(sub, "wasm.html")
	liteHTML, _ := fs.ReadFile(sub, "index.html")

	r.GET("/", func(c *gin.Context) {
		c.Header(headerCacheControl, cacheNoCache)
		if resolveWasmDir() != "" {
			c.Data(http.StatusOK, contentTypeHTML, wasmHTML)
			return
		}
		c.Data(http.StatusOK, contentTypeHTML, liteHTML)
	})
	r.GET("/lite", func(c *gin.Context) {
		c.Header(headerCacheControl, cacheNoCache)
		c.Data(http.StatusOK, contentTypeHTML, liteHTML)
	})
	r.GET("/wasm_exec.js", func(c *gin.Context) {
		dir := resolveWasmDir()
		if dir == "" {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header(headerCacheControl, cacheNoCache)
		c.File(filepath.Join(dir, "wasm_exec.js"))
	})
	r.GET("/gix.wasm", func(c *gin.Context) {
		dir := resolveWasmDir()
		if dir == "" {
			c.Status(http.StatusNotFound)
			return
		}
		c.Header(headerCacheControl, cacheNoCache)
		c.Header("Vary", "Accept-Encoding")
		gzPath := filepath.Join(dir, "gix.wasm.gz")
		if strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
			if _, err := os.Stat(gzPath); err == nil {
				c.Header("Content-Encoding", "gzip")
				c.Header("Content-Type", "application/wasm")
				c.File(gzPath)
				return
			}
		}
		c.Header("Content-Type", "application/wasm")
		c.File(filepath.Join(dir, "gix.wasm"))
	})

	r.GET("/app.css", serveEmbedded("app.css", "text/css; charset=utf-8", "public, max-age=300"))
	r.GET("/app.js", serveEmbedded("app.js", "application/javascript; charset=utf-8", "public, max-age=300"))
	r.GET("/manifest.webmanifest", serveEmbedded("manifest.webmanifest", "application/manifest+json; charset=utf-8", "public, max-age=3600"))
	r.GET("/sw.js", serveEmbedded("sw.js", "application/javascript; charset=utf-8", cacheNoCache))
	r.GET("/icon.png", serveEmbedded("icon.png", "image/png", "public, max-age=86400"))
}

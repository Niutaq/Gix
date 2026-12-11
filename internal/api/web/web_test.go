package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRegisterRoutes_ServesPWA(t *testing.T) {
	t.Setenv("GIX_WASM_DIR", t.TempDir())
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterRoutes(r)

	checks := []struct {
		path     string
		wantType string
	}{
		{"/", "text/html"},
		{"/lite", "text/html"},
		{"/app.css", "text/css"},
		{"/app.js", "application/javascript"},
		{"/manifest.webmanifest", "application/manifest+json"},
		{"/sw.js", "application/javascript"},
		{"/icon.png", "image/png"},
	}

	for _, tc := range checks {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Errorf("GET %s status = %d, want 200", tc.path, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, tc.wantType) {
			t.Errorf("GET %s Content-Type = %q, want %q", tc.path, ct, tc.wantType)
		}
		if w.Body.Len() == 0 {
			t.Errorf("GET %s returned empty body", tc.path)
		}
	}
}

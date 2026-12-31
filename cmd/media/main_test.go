package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithMediaTrailerAndCastCSPAndTVNoStore(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-src 'self'; script-src 'self'")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>ok</html>"))
	})

	h := withMediaTrailerAndCastCSP(inner)

	for _, path := range []string{"/tv", "/tv/", "/tv/discover"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		h.ServeHTTP(rec, req)

		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want %q", path, got, "no-store")
		}
		if got := rec.Header().Get("Pragma"); got != "no-cache" {
			t.Errorf("GET %s Pragma = %q, want %q", path, got, "no-cache")
		}
		csp := rec.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "youtube-nocookie.com") || !strings.Contains(csp, "gstatic.com") {
			t.Errorf("GET %s CSP missing trailer/cast origins: %q", path, csp)
		}
	}

	// Non-/tv paths must retain their original Cache-Control header
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/_app/immutable/entry/app.js", nil)
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Cache-Control"); got != "public, max-age=3600" {
		t.Errorf("non-/tv Cache-Control = %q, want preserved", got)
	}
}

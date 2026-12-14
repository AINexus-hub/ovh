package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
)

func TestUIAssetDelivery(t *testing.T) {
	const js = "/assets/index-ab_C-123.js"
	const css = "/assets/index-12345678.css"
	dist := fstest.MapFS{
		"index.html":                   {Data: []byte("html")},
		"assets/index-ab_C-123.js":     {Data: []byte("plain")},
		"assets/index-ab_C-123.js.br":  {Data: []byte("brotli")},
		"assets/index-ab_C-123.js.gz":  {Data: []byte("gzip")},
		"assets/index-12345678.css":    {Data: []byte("css")},
		"assets/index-12345678.css.gz": {Data: []byte("compressed-css")},
		"assets/unversioned.js":        {Data: []byte("other")},
	}
	r := gin.New()
	mountUI(r, dist)
	for _, tc := range []struct {
		name, path, accept, encoding, body string
	}{
		{"brotli", js, "gzip, deflate, br", "br", "brotli"},
		{"gzip", js, "GZip", "gzip", "gzip"},
		{"prefer gzip", js, "br;q=0.5, gzip", "gzip", "gzip"},
		{"exclude brotli", js, "br;q=0, *", "gzip", "gzip"},
		{"exclude both", js, "br;q=0, gzip;q=0", "", "plain"},
		{"prefer identity", js, "identity, gzip;q=0.1", "", "plain"},
		{"unsupported", js, "zstd", "", "plain"},
		{"no encoding", js, "", "", "plain"},
		{"missing brotli", css, "br, gzip", "gzip", "compressed-css"},
		{"original css", css, "br", "", "css"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Accept-Encoding", tc.accept)
			w := httptest.NewRecorder()
			w.Header().Add("Vary", "Origin")
			r.ServeHTTP(w, req)
			h := w.Header()
			if w.Code != 200 || w.Body.String() != tc.body || h.Get("Content-Encoding") != tc.encoding {
				t.Fatalf("got %d, %q, %v", w.Code, w.Body, h)
			}
			wantType := "javascript"
			if tc.path == css {
				wantType = "text/css"
			}
			if !strings.Contains(h.Get("Content-Type"), wantType) || w.Result().ContentLength != int64(w.Body.Len()) ||
				h.Get("Cache-Control") != "public, max-age=31536000, immutable" || strings.Join(h.Values("Vary"), ",") != "Origin,Accept-Encoding" {
				t.Fatalf("incorrect headers: %v", h)
			}
		})
	}
	for _, target := range []string{"/", "/index.html", "/monitor", "/assets/unversioned.js", "/api/missing"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept-Encoding", "br")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if strings.Contains(w.Header().Get("Cache-Control"), "immutable") || w.Header().Get("Content-Encoding") != "" {
			t.Errorf("unexpected headers for %s: %v", target, w.Header())
		}
		switch target {
		case "/api/missing":
			if w.Code != 404 || !strings.Contains(w.Header().Get("Content-Type"), "json") {
				t.Fatalf("bad API fallback: %v", w)
			}
		case "/assets/unversioned.js":
			if w.Body.String() != "other" {
				t.Fatalf("bad public asset: %v", w)
			}
		default:
			if w.Body.String() != "html" || w.Header().Get("Cache-Control") != "no-cache" {
				t.Fatalf("bad SPA fallback: %v", w)
			}
		}
	}
}

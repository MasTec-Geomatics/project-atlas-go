package httpapi

import (
	_ "embed"
	"net/http"
)

//go:embed docs.html
var docsHTML []byte

//go:embed docs.js
var docsJS []byte

func docsHandler(contentType string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", contentType+"; charset=utf-8")
		_, _ = w.Write(body)
	}
}

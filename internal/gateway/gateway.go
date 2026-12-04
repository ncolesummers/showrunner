// Package gateway is the browser-facing entry point: the API, sessions, and
// the embedded web UI.
package gateway

import (
	"io"
	"log/slog"
	"net/http"
)

// New returns the gateway's HTTP handler.
func New(logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"status":"ok"}`); err != nil {
			logger.ErrorContext(r.Context(), "write healthz response", "error", err)
		}
	})
	return mux
}

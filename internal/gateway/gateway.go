// Package gateway is the browser-facing entry point: the API, sessions, and
// the embedded web UI.
package gateway

import (
	"context"
	"io"
	"log/slog"
	"net/http"
)

// New returns the gateway's HTTP handler. ready reports whether the
// gateway's dependencies are reachable.
func New(logger *slog.Logger, ready func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeStatus(w, r, logger, http.StatusOK, "ok")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := ready(r.Context()); err != nil {
			logger.WarnContext(r.Context(), "gateway not ready", "error", err)
			writeStatus(w, r, logger, http.StatusServiceUnavailable, "unavailable")
			return
		}
		writeStatus(w, r, logger, http.StatusOK, "ok")
	})
	return mux
}

func writeStatus(w http.ResponseWriter, r *http.Request, logger *slog.Logger, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if _, err := io.WriteString(w, `{"status":"`+status+`"}`); err != nil {
		logger.ErrorContext(r.Context(), "write status response", "error", err)
	}
}

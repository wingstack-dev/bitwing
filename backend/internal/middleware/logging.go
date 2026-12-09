// Package middleware provides HTTP middleware for the bitwing API server.
package middleware

import (
	"crypto/rand"
	"net/http"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/logger"
)

// HTTPLogging logs each request with method, path, status, duration, and bytes,
// at error≥500, warn≥400, info otherwise.
func HTTPLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-Id")
		if reqID == "" {
			reqID = rand.Text()
		}
		reqLogger := logger.WithFields("request_id", reqID, "method", r.Method, "path", r.URL.Path)

		ctx := logger.WithLogger(r.Context(), reqLogger)
		r = r.WithContext(ctx)

		ww := &responseWriter{ResponseWriter: w}
		var writer http.ResponseWriter = ww
		if _, ok := w.(http.Flusher); ok {
			writer = &flushWriter{ww}
		}
		start := time.Now()

		reqLogger.Info("request started", nil)
		next.ServeHTTP(writer, r)

		status := ww.status
		fields := map[string]any{
			"status":      status,
			"bytes":       ww.bytes,
			"duration_ms": time.Since(start).Milliseconds(),
		}

		switch {
		case status >= 500:
			reqLogger.Error("request completed", nil, fields)
		case status >= 400:
			reqLogger.Warn("request completed", fields)
		default:
			reqLogger.Info("request completed", fields)
		}
	})
}

type responseWriter struct {
	http.ResponseWriter
	status, bytes int
}

func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	if status >= 100 && status < 200 {
		w.ResponseWriter.WriteHeader(status)
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}

type flushWriter struct{ *responseWriter }

func (w *flushWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	w.ResponseWriter.(http.Flusher).Flush()
}

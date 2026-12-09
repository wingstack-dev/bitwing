package app

import (
	"context"
	"net/http"
	"path"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
)

type originalRequestKey struct{}

// safety: identifiers stay opaque so escapes reach the same validation as other input.
func route(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if original, ok := r.Context().Value(originalRequestKey{}).(*http.Request); ok {
			r.URL = original.URL
		}

		next(w, r)
	}
}

func routed(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.RawPath
		if rawPath == "" {
			rawPath = r.URL.Path
		}
		if !strings.HasPrefix(rawPath, ledger.PathPrefix+"/") && (rawPath != r.URL.Path || path.Clean(rawPath) != strings.TrimSuffix(rawPath, "/") && rawPath != "/") {
			if strings.Contains(rawPath, "//") {
				http.NotFound(w, r)
				return
			}
			// safety: escaped and dot identifiers must reach validation rather than another resource.
			original := r
			r = r.Clone(context.WithValue(r.Context(), originalRequestKey{}, original))
			copied := *r.URL
			copied.Path = rawPath
			copied.RawPath = ""
			parts := strings.Split(copied.EscapedPath(), "/")
			for i, part := range parts {
				if part == "." || part == ".." {
					parts[i] = strings.ReplaceAll(part, ".", "%2E")
				}
			}
			copied.RawPath = strings.Join(parts, "/")
			r.URL = &copied
		}
		handler, pattern := mux.Handler(r)
		if r.Method == http.MethodHead && strings.HasPrefix(pattern, "GET ") {
			probe := r.Clone(r.Context())
			probe.Method = http.MethodOptions
			handler, _ = mux.Handler(probe)
			handler.ServeHTTP(&methodResponse{ResponseWriter: w}, probe)
			return
		}
		if pattern == "" {
			handler.ServeHTTP(&methodResponse{ResponseWriter: w}, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

type methodResponse struct {
	http.ResponseWriter
	rejected bool
}

func (w *methodResponse) WriteHeader(status int) {
	if status == http.StatusMethodNotAllowed {
		w.rejected = true
		allowed := strings.Split(w.Header().Get("Allow"), ", ")
		w.Header().Del("Allow")
		w.Header().Del("Content-Type")
		w.Header().Del("X-Content-Type-Options")
		for _, method := range allowed {
			if method != http.MethodHead {
				w.Header().Add("Allow", method)
			}
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *methodResponse) Write(p []byte) (int, error) {
	if w.rejected {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

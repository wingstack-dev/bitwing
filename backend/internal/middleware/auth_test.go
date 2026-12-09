package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireToken(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	guarded := RequireToken("s3cret")(ok)

	cases := []struct {
		name   string
		path   string
		header string
		want   int
	}{
		{"correct token", "/api/work/tickets", "Bearer s3cret", http.StatusOK},
		{"missing header", "/api/work/tickets", "", http.StatusUnauthorized},
		{"wrong token", "/api/work/tickets", "Bearer nope", http.StatusUnauthorized},
		{"bare token without scheme", "/api/work/tickets", "s3cret", http.StatusUnauthorized},
		{"healthz exempt", "/healthz", "", http.StatusOK},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.header != "" {
				req.Header.Set("Authorization", c.header)
			}
			rec := httptest.NewRecorder()
			guarded.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Errorf("status = %d, want %d", rec.Code, c.want)
			}
		})
	}
}

package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestTimeoutReportsExpiredRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		handler := Timeout(time.Second)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		if response.Code != http.StatusGatewayTimeout {
			t.Fatalf("status %d, want 504", response.Code)
		}
	})
}

func TestTimeoutCancelsCompletedRequest(t *testing.T) {
	var requestContext context.Context
	handler := Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestContext = r.Context()
		w.WriteHeader(http.StatusCreated)
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/", nil))
	if response.Code != http.StatusCreated || requestContext.Err() != context.Canceled {
		t.Fatalf("status %d, context %v", response.Code, requestContext.Err())
	}
}

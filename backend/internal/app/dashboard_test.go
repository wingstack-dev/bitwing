package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/config"
)

func TestDashboardSettingsUseConfiguredActorOrCLIDefault(t *testing.T) {
	for _, tc := range []struct {
		name, configured, agent, user, want string
	}{
		{"explicit actor", "reviewer", "assistant", "operator", "reviewer"},
		{"agent overrides user", "", "assistant", "operator", "assistant"},
		{"user fallback", "", "", "operator", "operator"},
		{"no attribution environment", "", "", "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BITWING_AGENT", tc.agent)
			t.Setenv("USER", tc.user)
			ctx := context.Background()
			srv, err := NewServer(ctx, config.Config{
				HTTPAddr:     "127.0.0.1:43201",
				DatabasePath: filepath.Join(t.TempDir(), "ledger.db"),
				OwnerActor:   tc.configured,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Shutdown(ctx)

			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://localhost:43201/api/dashboard/settings", nil))
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != http.StatusOK || err != nil || body["owner_actor"] != tc.want {
				t.Fatalf("status %d, body %s, want actor %q", rec.Code, rec.Body, tc.want)
			}
		})
	}
}

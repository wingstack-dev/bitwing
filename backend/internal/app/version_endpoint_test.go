package app

import (
	"encoding/json"
	"net/http"
	"testing"
)

// Under `go test` the VCS stamp is absent, so this asserts the endpoint's shape
// and a populated go_version rather than a specific revision.
func TestVersionEndpointReportsBuild(t *testing.T) {
	ts := newTestServer(t)

	resp, err := http.Get(ts.URL + "/version")
	if err != nil {
		t.Fatalf("GET /version: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var got serverBuildInfo
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.GoVersion == "" {
		t.Errorf("go_version is empty; endpoint did not report build info: %+v", got)
	}
}

func TestVersionEndpointGatedByToken(t *testing.T) {
	ts := newTokenServer(t, "s3cret")

	resp, err := ts.Client().Get(ts.URL + "/version")
	if err != nil {
		t.Fatalf("GET /version: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 without token", resp.StatusCode)
	}
}

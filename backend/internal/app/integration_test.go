// Package app_test holds integration tests for the bitwing HTTP API. They
// require a running server: set BITWING_TEST_URL to point at one, or they skip.
// Start an isolated API with bitwing serve before setting BITWING_TEST_URL.
package app_test

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

func integrationBase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("BITWING_TEST_URL")
	if base == "" {
		t.Skip("BITWING_TEST_URL not set; skipping integration tests")
	}
	return base
}

func waitForServer(t *testing.T, base string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/healthz")
		if err == nil && resp.StatusCode == http.StatusOK {
			resp.Body.Close()
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatalf("server at %s did not become healthy within 15s", base)
}

func TestIntegration_Health(t *testing.T) {
	base := integrationBase(t)
	waitForServer(t, base)

	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected 200, got %d", resp.StatusCode)
	}

	var body map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("expected status=ok, got %q", body["status"])
	}
}

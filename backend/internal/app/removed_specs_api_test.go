package app

import (
	"net/http"
	"testing"
)

func TestRemovedSpecRoutesReturnNotFound(t *testing.T) {
	ts := newTestServer(t)
	for _, path := range []string{
		"/api/repos",
		"/api/repos/bitwing/specs",
		"/api/repos/bitwing/specs/OLD-1",
	} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want 404", path, resp.StatusCode)
		}
	}
}

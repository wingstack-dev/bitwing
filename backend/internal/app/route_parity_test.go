package app

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestRouteParity(t *testing.T) {
	ts := newTestServer(t)
	cases := []struct {
		method, path string
		status       int
	}{
		{"GET", "/docs", 200},
		{"GET", "/healthz", 200},
		{"GET", "/version", 200},
		{"GET", "/api/ledger", 200},
		{"GET", "/api/work/summary", 200},
		{"GET", "/api/work/inbox", 200},
		{"GET", "/api/work/queue", 200},
		{"GET", "/api/work/delivery-profiles", 200},
		{"POST", "/api/work/delivery-profiles", 400},
		{"GET", "/api/work/delivery-profiles/BW-999999", 404},
		{"GET", "/api/work/tickets", 200},
		{"POST", "/api/work/tickets", 400},
		{"GET", "/api/work/tickets/BW-999999", 404},
		{"GET", "/api/work/tickets/BW-999999/delivery-contract", 404},
		{"POST", "/api/work/tickets/BW-999999/delivery-contract/pins", 400},
		{"POST", "/api/work/tickets/BW-999999/delivery-contract/opt-outs", 400},
		{"GET", "/api/work/tickets/BW-999999/stages", 200},
		{"PATCH", "/api/work/tickets/BW-999999", 400},
		{"POST", "/api/work/tickets/BW-999999/comments", 400},
		{"POST", "/api/work/tickets/BW-999999/labels", 400},
		{"POST", "/api/work/tickets/BW-999999/links", 400},
		{"DELETE", "/api/work/tickets/BW-999999/links", 400},
		{"POST", "/api/work/tickets/BW-999999/close", 400},
		{"GET", "/api/work/tickets/BW-999999/revisions", 200},
		{"POST", "/api/work/tickets/BW-999999/escalation/resolve", 400},
		{"POST", "/api/work/tickets/BW-999999/escalation/handoff", 400},
		{"GET", "/api/work/tickets/BW-999999/ext", 404},
		{"GET", "/api/work/tickets/BW-999999/timeline", 404},
		{"GET", "/api/work/tickets/BW-999999/report", 404},
		{"POST", "/api/work/acks", 400},
		{"GET", "/api/work/search", 200},
		{"GET", "/api/work/groups", 200},
		{"POST", "/api/work/groups", 400},
		{"GET", "/api/work/groups/BW-999999", 400},
		{"PATCH", "/api/work/groups/BW-999999", 400},
		{"POST", "/api/work/groups/BW-999999/tickets", 400},
		{"POST", "/api/work/groups/BW-999999/snooze", 400},
		{"POST", "/api/work/tickets/BW-999999/snooze", 400},
		{"GET", "/api/work/findings", 200},
		{"GET", "/api/work/findings/facets", 200},
		{"POST", "/api/work/findings", 400},
		{"GET", "/api/work/checks", 200},
		{"GET", "/api/work/findings/999999", 404},
		{"POST", "/api/work/findings/999999/promote", 404},
		{"POST", "/api/work/findings/999999/dismiss", 400},
		{"GET", "/api/work/workflow-definitions", 200},
		{"POST", "/api/work/workflow-definitions", 400},
		{"GET", "/api/work/workflow-definitions/missing", 404},
		{"GET", "/api/work/workflow-runs", 200},
		{"POST", "/api/work/workflow-runs", 400},
		{"GET", "/api/work/workflow-runs/999999", 404},
		{"GET", "/api/work/workflow-runs/999999/next", 404},
		{"PATCH", "/api/work/workflow-runs/999999/steps/BW-999999", 400},
		{"POST", "/api/work/workflow-runs/999999/finish", 400},
		{"POST", "/api/work/workflow-runs/999999/cancel", 400},
		{"GET", "/api/work/chore-definitions", 200},
		{"POST", "/api/work/chore-definitions", 400},
		{"GET", "/api/work/chore-definitions/missing", 404},
		{"POST", "/api/work/chore-definitions/missing/claim", 400},
		{"POST", "/api/work/chore-definitions/missing/toggle", 400},
		{"GET", "/api/work/chore-runs", 200},
		{"GET", "/api/work/chore-runs/summary", 200},
		{"GET", "/api/work/chore-runs/999999/outcome", 404},
		{"POST", "/api/work/chore-runs/999999/deliver", 400},
		{"GET", "/api/work/chore-outcomes", 200},
		{"GET", "/api/work/activity", 200},
		{"POST", "/api/work/activity", 400},
		{"GET", "/api/work/brief", 200},
	}
	for _, tc := range cases {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req, _ := http.NewRequest(tc.method, ts.URL+tc.path, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			io.Copy(io.Discard, resp.Body)
			if resp.StatusCode != tc.status {
				t.Errorf("%s %s: status %d", tc.method, tc.path, resp.StatusCode)
			}
		})
	}
	allowed := map[string][]string{}
	for _, tc := range cases {
		allowed[tc.path] = append(allowed[tc.path], tc.method)
	}
	for path, methods := range allowed {
		t.Run("OPTIONS"+path, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodOptions, ts.URL+path, nil)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			got := resp.Header.Values("Allow")
			slices.Sort(got)
			slices.Sort(methods)
			if resp.StatusCode != http.StatusMethodNotAllowed || len(body) != 0 || !slices.Equal(slices.Compact(got), methods) {
				t.Errorf("status=%d body=%q Allow=%s, want 405, empty, %s", resp.StatusCode, body, strings.Join(got, ","), strings.Join(methods, ","))
			}
		})
	}
}

func TestRouteRejections(t *testing.T) {
	ts := newTestServer(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"HEAD", "/healthz", 405},
		{"OPTIONS", "/healthz", 405},
		{"POST", "/healthz", 405},
		{"GET", "/healthz/", 404},
		{"GET", "/api/work/tickets/", 404},
		{"GET", "/api/work//tickets", 404},
		{"GET", "/api/work/../healthz", 404},
		{"GET", "/api/work/tickets/..", 400},
		{"GET", "/api/work/tickets/.", 400},
		{"GET", "/api/operations//missing", 307},
		{"GET", "/%68ealthz", 404},
		{"HEAD", "/%68ealthz", 404},
		{"OPTIONS", "/%68ealthz", 404},
		{"GET", "/api/work/tickets/BW%2D999999", 400},
		{"GET", "/api/work/tickets/BW-999999%2Fcomments", 400},
		{"GET", "/api/operations", 307},
		{"GET", "/api/operations/", 404},
		{"GET", "/unknown", 404},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			req, _ := http.NewRequest(tc.method, ts.URL+tc.path, nil)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Errorf("status %d, want %d", resp.StatusCode, tc.status)
			}
		})
	}
}

func TestLedgerRootRedirectPreservesQuery(t *testing.T) {
	ts := newTestServer(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Get(ts.URL + "/api/operations?source=test")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got := response.Header.Get("Location"); response.StatusCode != http.StatusTemporaryRedirect || got != "/api/operations/?source=test" {
		t.Fatalf("status %d, Location %q", response.StatusCode, got)
	}
}

func TestRouteValidationUsesDecodedOrdinaryEscapes(t *testing.T) {
	ts := newTestServer(t)
	response, err := http.Get(ts.URL + "/api/work/tickets/%20")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var body struct {
		Error string `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadRequest || body.Error != `invalid ticket id " ": expected BW-<n> or <n>` {
		t.Fatalf("status %d, error %q", response.StatusCode, body.Error)
	}
}

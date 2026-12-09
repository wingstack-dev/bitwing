package app

import (
	"net/http"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func TestChecklistAPIExecutesARecordedRun(t *testing.T) {
	ts := newTestServer(t)
	var definition work.ChecklistDefinition
	input := work.ChecklistPublish{Definition: work.ChecklistDefinition{Name: "example-release", Title: "Example release", Steps: []work.ChecklistStepDefinition{{Key: "verify", Title: "Verify", Instructions: "Verify output", Required: true}}}}
	if code := postJSON(t, ts.URL+"/api/work/workflow-definitions", input, &definition); code != http.StatusCreated {
		t.Fatalf("publish: %d", code)
	}
	if definition.Version != 1 {
		t.Fatalf("version: %+v", definition)
	}
	var definitions []work.ChecklistDefinition
	if code := getJSON(t, ts.URL+"/api/work/workflow-definitions", &definitions); code != 200 || len(definitions) != 1 {
		t.Fatalf("list: %d %+v", code, definitions)
	}
	var shown work.ChecklistDefinition
	if code := getJSON(t, ts.URL+"/api/work/workflow-definitions/example-release?version=1", &shown); code != 200 || shown.Name != definition.Name {
		t.Fatalf("definition: %d %+v", code, shown)
	}
	var run work.ChecklistRun
	start := work.ChecklistStart{Name: definition.Name, IdempotencyKey: "api-start"}
	if code := postJSON(t, ts.URL+"/api/work/workflow-runs", start, &run); code != 201 {
		t.Fatalf("start: %d", code)
	}
	if run.Key != "WR-1" || len(run.Steps) != 1 {
		t.Fatalf("run: %+v", run)
	}
	url := ts.URL + "/api/work/workflow-runs/WR-1"
	var next work.ChecklistNext
	if code := getJSON(t, url+"/next", &next); code != 200 || next.Step == nil || next.Step.Key != "verify" {
		t.Fatalf("next: %d %+v", code, next)
	}
	if code := postJSON(t, url+"/finish", work.ChecklistFinish{}, nil); code != 400 {
		t.Fatalf("unfinished finish: %d", code)
	}
	if code := sendJSON(t, http.MethodPatch, url+"/steps/verify", work.ChecklistStepUpdate{Status: "done"}, nil); code != 400 {
		t.Fatalf("missing evidence: %d", code)
	}
	revision := 0
	update := work.ChecklistStepUpdate{Status: "done", Evidence: "https://example.test/check/1", ExpectedRevision: &revision, Actor: "api-agent"}
	if code := sendJSON(t, http.MethodPatch, url+"/steps/verify", update, &run); code != 200 || run.Steps[0].Revision != 1 {
		t.Fatalf("step: %d %+v", code, run)
	}
	if code := sendJSON(t, http.MethodPatch, url+"/steps/verify", update, nil); code != 409 {
		t.Fatalf("stale step: %d", code)
	}
	if code := postJSON(t, url+"/finish", work.ChecklistFinish{Actor: "api-agent"}, &run); code != 200 || run.Status != "done" {
		t.Fatalf("finish: %d %+v", code, run)
	}
	var page work.ChecklistRunPage
	if code := getJSON(t, ts.URL+"/api/work/workflow-runs?status=done&limit=1", &page); code != 200 || page.Total != 1 || page.Runs[0].RequiredDone != 1 {
		t.Fatalf("runs: %d %+v", code, page)
	}
	if code := getJSON(t, url, &run); code != 200 || len(run.Events) != 3 {
		t.Fatalf("detail: %d %+v", code, run)
	}
	if code := postJSON(t, url+"/cancel", work.ChecklistCancel{Reason: "late"}, nil); code != 400 {
		t.Fatalf("cancel done: %d", code)
	}
	start.IdempotencyKey = "second"
	if code := postJSON(t, ts.URL+"/api/work/workflow-runs", start, &run); code != 201 {
		t.Fatal(code)
	}
	if code := postJSON(t, ts.URL+"/api/work/workflow-runs/2/cancel", work.ChecklistCancel{Reason: "superseded"}, &run); code != 200 || run.Status != "cancelled" {
		t.Fatalf("cancel: %d %+v", code, run)
	}
	if code := sendJSON(t, http.MethodPatch, ts.URL+"/api/work/workflow-runs/2/steps/verify", update, nil); code != 400 {
		t.Fatalf("edit cancelled: %d", code)
	}
}

func TestChecklistAPIRejectsInvalidInputs(t *testing.T) {
	ts := newTestServer(t)
	var body map[string]any
	for _, path := range []string{"/workflow-runs/WR-99", "/workflow-definitions/missing"} {
		if code := getJSON(t, ts.URL+"/api/work"+path, &body); code != 404 {
			t.Fatalf("%s: %d", path, code)
		}
	}
	for _, path := range []string{"/workflow-runs/nope", "/workflow-runs?limit=201", "/workflow-runs?page=nope", "/workflow-runs?status=unknown", "/workflow-definitions/missing?version=-1"} {
		if code := getJSON(t, ts.URL+"/api/work"+path, &body); code != 400 {
			t.Fatalf("%s: %d", path, code)
		}
	}
	if code := postJSON(t, ts.URL+"/api/work/workflow-definitions", map[string]any{"definition": map[string]any{"name": "valid", "role": "agent"}}, nil); code != 400 {
		t.Fatalf("unknown definition field: %d", code)
	}
	if code := postJSON(t, ts.URL+"/api/work/workflow-runs", map[string]any{"name": "valid", "dispatch": true}, nil); code != 400 {
		t.Fatalf("unknown start field: %d", code)
	}
}

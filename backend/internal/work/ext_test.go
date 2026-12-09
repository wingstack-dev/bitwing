package work

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSetExt_RunnerRunLinkRoundTrips(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "driven by a run"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	payload := `{"run_url":"http://localhost:4780/runs/91","lane":"builder"}`
	if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(payload)); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, err := s.GetExt(ctx, tk.ID, "runner")
	if err != nil {
		t.Fatalf("get: %v", err)
	}

	var back map[string]string
	if err := json.Unmarshal(got.Data, &back); err != nil {
		t.Fatalf("stored payload is not readable JSON: %v", err)
	}
	if back["run_url"] != "http://localhost:4780/runs/91" || back["lane"] != "builder" {
		t.Fatalf("payload = %v, want the run url and lane written", back)
	}
}

func TestSetExt_UnknownNamespaceRoundTripsUnchanged(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "driven by something else"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	payload := `{"harness":"nobody-has-shipped-this","depth":3,"nested":{"a":[1,2,{"b":null}]},"flag":true}`
	if _, err := s.SetExt(ctx, tk.ID, "wildcat", []byte(payload)); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, err := s.GetExt(ctx, tk.ID, "wildcat")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if string(got.Data) != payload {
		t.Fatalf("payload came back as %s, want it byte-for-byte unchanged: %s", got.Data, payload)
	}
}

// bitwing carries extension data and never acts on it: a ticket must behave identically with and without a payload.
func TestExt_DoesNotChangeTicketBehaviour(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	plain, err := s.CreateTicket(ctx, Ticket{Title: "no extension data", Priority: "P1"})
	if err != nil {
		t.Fatalf("create plain: %v", err)
	}
	decorated, err := s.CreateTicket(ctx, Ticket{Title: "no extension data", Priority: "P1"})
	if err != nil {
		t.Fatalf("create decorated: %v", err)
	}

	// safety: a payload full of words bitwing has real concepts for: most likely to move it if anything reads it.
	loaded := `{"status":"done","turn":"nobody","priority":"P0","blocked":true,` +
		`"readiness":"ready","requires_review":false,"lane":"builder"}`
	if _, err := s.SetExt(ctx, decorated.ID, "runner", []byte(loaded)); err != nil {
		t.Fatalf("set: %v", err)
	}

	a, err := s.GetTicket(ctx, plain.ID)
	if err != nil {
		t.Fatalf("get plain: %v", err)
	}
	b, err := s.GetTicket(ctx, decorated.ID)
	if err != nil {
		t.Fatalf("get decorated: %v", err)
	}

	if a.Status != b.Status {
		t.Fatalf("status diverged: plain %q, with extension data %q", a.Status, b.Status)
	}
	if a.Priority != b.Priority {
		t.Fatalf("priority diverged: plain %q, with extension data %q", a.Priority, b.Priority)
	}
	if a.Turn != b.Turn {
		t.Fatalf("turn diverged: plain %q, with extension data %q", a.Turn, b.Turn)
	}

	awA, err := s.TicketAwaiting(ctx, plain.ID)
	if err != nil {
		t.Fatalf("awaiting plain: %v", err)
	}
	awB, err := s.TicketAwaiting(ctx, decorated.ID)
	if err != nil {
		t.Fatalf("awaiting decorated: %v", err)
	}
	if len(awA) != len(awB) {
		t.Fatalf("awaiting diverged: plain %d entries, with extension data %d", len(awA), len(awB))
	}

	scoreA := ScoreTicket(a, nil, time.Now())
	scoreB := ScoreTicket(b, nil, time.Now())
	if scoreA.Total != scoreB.Total {
		t.Fatalf("score diverged: plain %v, with extension data %v", scoreA.Total, scoreB.Total)
	}
}

func TestSetExt_RejectsMalformedAndOversized(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "guarded"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	cases := []struct {
		name string
		data string
	}{
		{"malformed json", `{"run_url": }`},
		{"not json at all", `run_url=http://example.com`},
		{"bare scalar", `"just a string"`},
		{"array", `[1,2,3]`},
		{"null", `null`},
		{"empty", ``},
		{"oversized", `{"pad":"` + strings.Repeat("x", MaxExtBytes) + `"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(c.data)); err == nil {
				t.Fatalf("%s was accepted, want it rejected", c.name)
			}
			if _, err := s.GetExt(ctx, tk.ID, "runner"); !errors.Is(err, ErrExtNotFound) {
				t.Fatalf("a rejected payload must leave nothing stored, got err %v", err)
			}
		})
	}
}

func TestSetExt_RejectsUnusableNamespace(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "guarded"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for _, ns := range []string{"", "Runner", "runner app", "9lives", "runner.app", strings.Repeat("a", 65)} {
		if _, err := s.SetExt(ctx, tk.ID, ns, []byte(`{"a":1}`)); err == nil {
			t.Fatalf("namespace %q was accepted, want it rejected", ns)
		}
	}
}

func TestExt_NamespacesDoNotInterfere(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "two consumers"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(`{"lane":"builder"}`)); err != nil {
		t.Fatalf("set runner: %v", err)
	}
	if _, err := s.SetExt(ctx, tk.ID, "cursor", []byte(`{"thread":"abc"}`)); err != nil {
		t.Fatalf("set cursor: %v", err)
	}

	all, err := s.ListExt(ctx, tk.ID)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("list returned %d namespaces, want 2", len(all))
	}

	removed, err := s.ClearExt(ctx, tk.ID, "runner")
	if err != nil {
		t.Fatalf("clear: %v", err)
	}
	if !removed {
		t.Fatal("clearing a namespace that exists should report it was removed")
	}
	if _, err := s.GetExt(ctx, tk.ID, "runner"); !errors.Is(err, ErrExtNotFound) {
		t.Fatalf("cleared namespace still readable, err = %v", err)
	}
	other, err := s.GetExt(ctx, tk.ID, "cursor")
	if err != nil {
		t.Fatalf("clearing one namespace disturbed the other: %v", err)
	}
	if string(other.Data) != `{"thread":"abc"}` {
		t.Fatalf("surviving namespace = %s, want it untouched", other.Data)
	}
}

func TestSetExt_ReplacesRatherThanMerges(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "replaced"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(`{"lane":"builder","run":1}`)); err != nil {
		t.Fatalf("first set: %v", err)
	}
	if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(`{"lane":"reviewer"}`)); err != nil {
		t.Fatalf("second set: %v", err)
	}
	got, err := s.GetExt(ctx, tk.ID, "runner")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if string(got.Data) != `{"lane":"reviewer"}` {
		t.Fatalf("payload = %s, want the second set to have replaced the first whole", got.Data)
	}
}

func TestGetExt_AbsentNamespaceIsNotAnEmptyValue(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "absent"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := s.GetExt(ctx, tk.ID, "runner"); !errors.Is(err, ErrExtNotFound) {
		t.Fatalf("reading an unset namespace = %v, want ErrExtNotFound", err)
	}
	if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(`{}`)); err != nil {
		t.Fatalf("set empty object: %v", err)
	}
	got, err := s.GetExt(ctx, tk.ID, "runner")
	if err != nil {
		t.Fatalf("an empty object is a stored value and must read back: %v", err)
	}
	if string(got.Data) != `{}` {
		t.Fatalf("payload = %s, want {}", got.Data)
	}
	removed, err := s.ClearExt(ctx, tk.ID, "nobody")
	if err != nil {
		t.Fatalf("clear absent: %v", err)
	}
	if removed {
		t.Fatal("clearing a namespace that was never set should report nothing removed")
	}
}

func TestExtLinks_OnlyUrlAndLabel(t *testing.T) {
	fields := []ExtField{
		{Namespace: "runner", Data: json.RawMessage(`{"url":"http://localhost:4780/runs/91","label":"run 91","lane":"builder"}`)},
		{Namespace: "cursor", Data: json.RawMessage(`{"url":"http://example.com"}`)},
		{Namespace: "codex", Data: json.RawMessage(`{"label":"no url here"}`)},
		{Namespace: "quiet", Data: json.RawMessage(`{"lane":"builder","status":"done"}`)},
		{Namespace: "unsafe", Data: json.RawMessage(`{"url":"javascript:alert(1)","label":"not a link"}`)},
	}
	links := ExtLinks(fields)
	if len(links) != 1 {
		t.Fatalf("got %d links, want only the namespace carrying both url and label: %+v", len(links), links)
	}
	if links[0].Namespace != "runner" || links[0].Label != "run 91" {
		t.Fatalf("link = %+v, want the runner run link", links[0])
	}
}

func TestExtMap_InlineShape(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	tk, err := s.CreateTicket(ctx, Ticket{Title: "inline"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	m, err := s.ExtMap(ctx, tk.ID)
	if err != nil {
		t.Fatalf("map: %v", err)
	}
	if len(m) != 0 {
		t.Fatalf("map on a bare ticket = %v, want empty", m)
	}
	if _, err := s.SetExt(ctx, tk.ID, "runner", []byte(`{"lane":"builder"}`)); err != nil {
		t.Fatalf("set: %v", err)
	}
	m, err = s.ExtMap(ctx, tk.ID)
	if err != nil {
		t.Fatalf("map: %v", err)
	}
	if string(m["runner"]) != `{"lane":"builder"}` {
		t.Fatalf("inline map = %v, want the runner payload under its namespace", m)
	}
}

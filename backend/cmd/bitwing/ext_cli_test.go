package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTicketExt_RoundTripsInlineOnShow(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "driven by a run", "-o", "plain")

	mustRunCLI(t, ticketCmd(), "ext", "set", "-i", "BW-1", "--ns", "runner",
		"--data", `{"run_url":"http://localhost:4780/runs/91","lane":"builder"}`, "-o", "plain")
	mustRunCLI(t, ticketCmd(), "ext", "set", "-i", "BW-1", "--ns", "wildcat",
		"--data", `{"anything":{"bitwing":["has","never","heard","of"]}}`, "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var shown struct {
		Ext map[string]json.RawMessage `json:"ext"`
	}
	if err := json.Unmarshal([]byte(out), &shown); err != nil {
		t.Fatalf("show json: %v\n%s", err, out)
	}
	if len(shown.Ext) != 2 {
		t.Fatalf("show carried %d namespaces, want both: %v", len(shown.Ext), shown.Ext)
	}

	var fw map[string]string
	if err := json.Unmarshal(shown.Ext["runner"], &fw); err != nil {
		t.Fatalf("runner payload: %v", err)
	}
	if fw["run_url"] != "http://localhost:4780/runs/91" || fw["lane"] != "builder" {
		t.Fatalf("runner ext = %v, want the run url and lane", fw)
	}
	// safety: compared as data rather than as bytes, because show pretty-prints its whole payload.
	var wild, want any
	if err := json.Unmarshal(shown.Ext["wildcat"], &wild); err != nil {
		t.Fatalf("wildcat payload: %v", err)
	}
	if err := json.Unmarshal([]byte(`{"anything":{"bitwing":["has","never","heard","of"]}}`), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wild, want) {
		t.Fatalf("unknown namespace came back as %v, want %v", wild, want)
	}

	got := mustRunCLI(t, ticketCmd(), "ext", "get", "-i", "BW-1", "--ns", "runner", "-o", "json")
	if !strings.Contains(got, `"lane":"builder"`) {
		t.Fatalf("ext get = %s, want the stored payload", got)
	}

	// safety: decoded into a fresh value; unmarshalling into the old one would merge stale keys back in.
	mustRunCLI(t, ticketCmd(), "ext", "clear", "-i", "BW-1", "--ns", "runner", "-o", "plain")
	out = mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var after struct {
		Ext map[string]json.RawMessage `json:"ext"`
	}
	if err := json.Unmarshal([]byte(out), &after); err != nil {
		t.Fatalf("show json: %v", err)
	}
	if _, still := after.Ext["runner"]; still {
		t.Fatal("cleared namespace still on show")
	}
	if _, survived := after.Ext["wildcat"]; !survived {
		t.Fatal("clearing one namespace removed the other")
	}
}

func TestTicketExt_AbsentOnShowWhenUnset(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "bare", "-o", "plain")
	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	if strings.Contains(out, `"ext"`) {
		t.Fatalf("bare ticket served an ext key: %s", out)
	}
	if _, err := runCLI(t, ticketCmd(), "ext", "get", "-i", "BW-1", "--ns", "runner", "-o", "json"); err == nil {
		t.Fatal("reading an unset namespace should be an error, not an empty answer")
	}
}

func TestTicketExt_CLIRejectsBadInput(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "guarded", "-o", "plain")

	for _, c := range []struct{ name, ns, data string }{
		{"malformed json", "runner", `{"run_url": }`},
		{"array payload", "runner", `[1,2,3]`},
		{"uppercase namespace", "Runner", `{"a":1}`},
		{"oversized", "runner", `{"pad":"` + strings.Repeat("x", 70*1024) + `"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := runCLI(t, ticketCmd(), "ext", "set", "-i", "BW-1", "--ns", c.ns, "--data", c.data, "-o", "plain"); err == nil {
				t.Fatalf("%s was accepted", c.name)
			}
		})
	}
}

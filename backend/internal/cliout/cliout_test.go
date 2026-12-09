package cliout

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

func newCmd() *cli.Command {
	return &cli.Command{Use: "x", RunE: func(*cli.Command, []string) error { return nil }}
}

func TestResolveExplicitFormats(t *testing.T) {
	for flag, want := range map[string]Format{
		"pretty": Pretty,
		"json":   JSON,
		"plain":  Plain,
		"JSON":   JSON,
	} {
		cmd := newCmd()
		if err := cmd.Flags().Set("output", flag); err != nil {
			t.Fatalf("set output: %v", err)
		}
		got, err := Resolve(cmd)
		if err != nil || got != want {
			t.Errorf("Resolve(-o %s) = %q, %v; want %q", flag, got, err, want)
		}
	}
}

func TestResolveInvalidFormat(t *testing.T) {
	cmd := newCmd()
	if err := cmd.Flags().Set("output", "xml"); err != nil {
		t.Fatalf("set output: %v", err)
	}
	if _, err := Resolve(cmd); err == nil {
		t.Error("expected error for -o xml")
	}
}

func TestResolveAutoMatchesTTYDetection(t *testing.T) {
	got, err := Resolve(newCmd())
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	want := JSON
	if IsInteractiveStdout() {
		want = Pretty
	}
	if got != want {
		t.Errorf("auto Resolve = %q, want %q given IsInteractiveStdout=%v", got, want, IsInteractiveStdout())
	}
}

// A service manager runs `serve run` with no flag and stdout on a journal.
func TestRequirePlainAcceptsUnsetOutputAndRejectsStructured(t *testing.T) {
	if err := RequirePlain(newCmd()); err != nil {
		t.Errorf("unset --output: %v", err)
	}
	for flag, wantErr := range map[string]bool{"plain": false, "json": true, "pretty": true} {
		cmd := newCmd()
		if err := cmd.Flags().Set("output", flag); err != nil {
			t.Fatalf("set output: %v", err)
		}
		if err := RequirePlain(cmd); (err != nil) != wantErr {
			t.Errorf("-o %s: err = %v, want error %v", flag, err, wantErr)
		}
	}
}

func TestEmitJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := EmitJSON(&buf, map[string]int{"n": 1}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `"n":1`) || !strings.HasSuffix(out, "\n") {
		t.Errorf("EmitJSON output = %q, want compact JSON ending in newline", out)
	}
}

type ndRecord struct {
	Key   string `json:"key"`
	Title string `json:"title"`
}

// A truncating reader that keeps N lines must keep N whole records.
func TestEmitNDJSONOneRecordPerLine(t *testing.T) {
	var buf bytes.Buffer
	want := []ndRecord{{"BW-1", "first"}, {"BW-2", "second"}, {"BW-3", "third"}}
	if err := EmitNDJSON(&buf, want); err != nil {
		t.Fatalf("emit: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != len(want) {
		t.Fatalf("got %d lines for %d records:\n%s", len(lines), len(want), buf.String())
	}
	for i, line := range lines {
		var got ndRecord
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("line %d is not parseable on its own: %v (%q)", i, err, line)
		}
		if got != want[i] {
			t.Errorf("line %d = %+v, want %+v", i, got, want[i])
		}
	}
	if strings.Contains(buf.String(), "  ") {
		t.Errorf("EmitNDJSON indented its output:\n%s", buf.String())
	}
}

func TestEmitNDJSONNoEnvelope(t *testing.T) {
	var buf bytes.Buffer
	if err := EmitNDJSON(&buf, []ndRecord{{"BW-1", "first"}}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if got := buf.String(); !strings.HasPrefix(got, "{") || strings.Contains(got, "[") {
		t.Errorf("EmitNDJSON output = %q, want an unwrapped object per line", got)
	}
}

// An empty list is zero bytes, not "[]".
func TestEmitNDJSONEmptyWritesNothing(t *testing.T) {
	var buf bytes.Buffer
	if err := EmitNDJSON(&buf, []ndRecord{}); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("EmitNDJSON of an empty list wrote %q, want nothing", buf.String())
	}
}

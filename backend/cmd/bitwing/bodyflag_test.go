package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func newBodyFlagCmd() *cli.Command {
	c := &cli.Command{Use: "t", RunE: func(*cli.Command, []string) error { return nil }}
	c.Flags().StringP("message", "m", "", "")
	addBodyFileFlag(c, "body-file", "")
	return c
}

func TestResolveBodyFlag_Inline(t *testing.T) {
	c := newBodyFlagCmd()
	if err := c.ParseFlags([]string{"-m", "hello"}); err != nil {
		t.Fatal(err)
	}
	got, err := resolveBodyFlag(c, "message", "hello", "body-file")
	if err != nil {
		t.Fatal(err)
	}
	if got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
}

func TestResolveBodyFlag_File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(path, []byte("## Heading\n\nline with `backticks` and $(cmd)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newBodyFlagCmd()
	if err := c.ParseFlags([]string{"--body-file", path}); err != nil {
		t.Fatal(err)
	}
	got, err := resolveBodyFlag(c, "message", "", "body-file")
	if err != nil {
		t.Fatal(err)
	}
	want := "## Heading\n\nline with `backticks` and $(cmd)\n"
	if got != want {
		t.Fatalf("got %q, want exact file bytes %q", got, want)
	}
}

func TestResolveBodyFlag_Stdin(t *testing.T) {
	c := newBodyFlagCmd()
	c.SetIn(strings.NewReader("from stdin\n"))
	if err := c.ParseFlags([]string{"--body-file", "-"}); err != nil {
		t.Fatal(err)
	}
	got, err := resolveBodyFlag(c, "message", "", "body-file")
	if err != nil {
		t.Fatal(err)
	}
	if got != "from stdin\n" {
		t.Fatalf("got %q, want exact stdin bytes %q", got, "from stdin\n")
	}
}

func TestResolveBodyFlag_BothIsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newBodyFlagCmd()
	if err := c.ParseFlags([]string{"-m", "inline", "--body-file", path}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveBodyFlag(c, "message", "inline", "body-file"); err == nil {
		t.Fatal("want error when both --message and --body-file are set")
	}
}

func TestResolveBodyFlag_MissingFileIsError(t *testing.T) {
	c := newBodyFlagCmd()
	if err := c.ParseFlags([]string{"--body-file", filepath.Join(t.TempDir(), "nope.md")}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveBodyFlag(c, "message", "", "body-file"); err == nil {
		t.Fatal("want error for a missing file")
	}
}

func TestTicketCreateBodyFileCLI(t *testing.T) {
	useTempWorkDB(t)
	path := filepath.Join(t.TempDir(), "desc.md")
	body := "## Summary\n\nA body with a # header and `code`.\n\n## Background\n\nNone.\n\n## What\n\nDo the thing.\n\n## Why\n\nBecause $(it) must not touch the shell.\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, ticketCmd(), "create", "-t", "from a file", "--body-file", path, "-o", "plain")

	out := mustRunCLI(t, ticketCmd(), "show", "-i", "BW-1", "-o", "json")
	var tk work.Ticket
	if err := json.Unmarshal([]byte(out), &tk); err != nil {
		t.Fatalf("show output is not JSON: %v\n%s", err, out)
	}
	if tk.Body != body {
		t.Fatalf("ticket body = %q, want %q", tk.Body, body)
	}
}

func TestTicketCommentBodyFileCLI(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "gets a comment", "-o", "plain")
	path := filepath.Join(t.TempDir(), "comment.md")
	if err := os.WriteFile(path, []byte("resolved in `abc123`; see the # note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, ticketCmd(), "comment", "-i", "BW-1", "--body-file", path, "-o", "plain")
}

// --message-file is a hard cut, so the verbs that carried it reject it.
func TestCommentAndEscalationRejectMessageFile(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "needs a call", "-o", "plain")
	path := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(path, []byte("a note\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for name, args := range map[string][]string{
		"comment":            {"comment", "-i", "BW-1"},
		"escalation raise":   {"escalation", "raise", "-i", "BW-1"},
		"escalation handoff": {"escalation", "handoff", "-i", "BW-1", "--to", "owner"},
		"escalation resolve": {"escalation", "resolve", "-i", "BW-1"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runCLI(t, ticketCmd(), append(args, "--message-file", path, "-o", "plain")...)
			if err == nil || !strings.Contains(err.Error(), "unknown flag") {
				t.Errorf("--message-file gave %v, want an unknown-flag error", err)
			}
		})
	}
}

func TestEscalationBodyFileCLI(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, ticketCmd(), "create", "-t", "needs a call", "-o", "plain")
	dir := t.TempDir()
	for _, step := range []struct {
		name string
		body string
		args []string
	}{
		{"question.md", "flag or block?\n", []string{"raise", "-i", "BW-1"}},
		{"tried.md", "read the spec; still unclear\n", []string{"handoff", "-i", "BW-1", "--to", "security"}},
		{"answer.md", "ship behind a flag\n", []string{"resolve", "-i", "BW-1"}},
	} {
		path := filepath.Join(dir, step.name)
		if err := os.WriteFile(path, []byte(step.body), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRunCLI(t, escalationCmd(), append(step.args, "--body-file", path, "-o", "plain")...)
	}
}

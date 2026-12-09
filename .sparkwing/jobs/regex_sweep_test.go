package jobs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

// The sweeps read this file too, so the fixtures spell their patterns with an
// escape and a join rather than literally.
const (
	sweepEmDash    = "\u2014"
	sweepTrackerID = "TOD" + "-42"
	sweepTicketKey = "BW" + "-999"
)

// sweepGit forces signing and identity, so the fixture does not depend on the
// machine's git config.
func sweepGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{
		"-c", "user.name=gate",
		"-c", "user.email=gate@example.com",
		"-c", "commit.gpgsign=false",
	}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func sweepWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sweepFixtureRepo builds a git repo holding history and points the gate at it
// for the test. A real commit is what gives the staged diff a HEAD to compare against.
func sweepFixtureRepo(t *testing.T, history string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	sweepGit(t, root, "init", "-q")
	sweepWrite(t, filepath.Join(root, "NOTES.md"), history)
	sweepGit(t, root, "add", "-A")
	sweepGit(t, root, "commit", "-q", "-m", "history")
	t.Chdir(root)
	return root
}

func TestRegexSweepsIgnoreAFileTheCommitDoesNotTouch(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "a dash "+sweepEmDash+" and a "+sweepTrackerID+" id\n")
	ctx := commandCtx

	sweepWrite(t, filepath.Join(root, "internal", "clean.go"),
		"package internal\n\nfunc Clean() int { return 2 }\n")
	sweepGit(t, root, "add", "-A")

	if err := checkEmDashes(ctx); err != nil {
		t.Errorf("em-dash sweep charged the commit for untouched history: %v", err)
	}
	if err := checkTrackerIDs(ctx); err != nil {
		t.Errorf("tracker-id sweep charged the commit for untouched history: %v", err)
	}
}

func TestRegexSweepsRefuseWhatTheStagedChangeIntroduces(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	cases := []struct {
		name  string
		body  string
		check func(context.Context) error
	}{
		{"em dash", "package internal\n\n// Note " + sweepEmDash + " here.\nfunc Bad() int { return 3 }\n", checkEmDashes},
		{"tracker id", "package internal\n\n// See " + sweepTrackerID + ".\nfunc Bad() int { return 3 }\n", checkTrackerIDs},
		{"ticket key", "package internal\n\n// See " + sweepTicketKey + ".\nfunc Bad() int { return 3 }\n", checkTicketKeysInComments},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := sweepFixtureRepo(t, "clean history\n")

			sweepWrite(t, filepath.Join(root, "internal", "bad.go"), tc.body)
			sweepGit(t, root, "add", "-A")

			if err := tc.check(commandCtx); err == nil {
				t.Fatal("the sweep passed a staged change that introduces the pattern")
			}
		})
	}
}

// A key in help text is what a user types, so the gate reads comments only.
func TestTicketKeyGateAllowsAKeyInAStringLiteral(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "clean history\n")

	sweepWrite(t, filepath.Join(root, "internal", "help.go"),
		"package internal\n\n// Example prints the usage line.\nfunc Example() string { return \"bitwing ticket show -i "+sweepTicketKey+"\" }\n")
	sweepGit(t, root, "add", "-A")

	if err := checkTicketKeysInComments(commandCtx); err != nil {
		t.Errorf("the gate refused a key inside a string literal: %v", err)
	}
}

// The placeholder is how a doc comment names the key format without pointing
// at a ticket, so it has to survive the gate.
func TestTicketKeyGateAllowsThePlaceholderForm(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "clean history\n")

	sweepWrite(t, filepath.Join(root, "internal", "doc.go"),
		"package internal\n\n// Key formats an id as BW-<n>.\nfunc Key() string { return \"\" }\n")
	sweepGit(t, root, "add", "-A")

	if err := checkTicketKeysInComments(commandCtx); err != nil {
		t.Errorf("the gate refused the BW-<n> placeholder: %v", err)
	}
}

// A gate that cannot parse a file has judged nothing about it, so passing would
// report health it never established.
func TestTicketKeyGateRefusesAFileItCannotParse(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "clean history\n")

	sweepWrite(t, filepath.Join(root, "internal", "broken.go"), "package internal\n\nfunc Broken( {\n")
	sweepGit(t, root, "add", "-A")

	err := checkTicketKeysInComments(commandCtx)
	if err == nil {
		t.Fatal("the gate passed a file it could not parse")
	}
	if !strings.Contains(err.Error(), "could not be parsed") {
		t.Errorf("error = %v, want it to name the unread file", err)
	}
}

// The branch convention spells the key lowercase, and a pointer rots either way.
func TestTicketKeyGateRefusesTheLowercaseForm(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "clean history\n")

	sweepWrite(t, filepath.Join(root, "internal", "lower.go"),
		"package internal\n\n// fixed on "+strings.ToLower(sweepTicketKey)+".\nfunc Bad() int { return 3 }\n")
	sweepGit(t, root, "add", "-A")

	if err := checkTicketKeysInComments(commandCtx); err == nil {
		t.Fatal("the gate passed a lowercase ticket key in a comment")
	}
}

func TestTicketKeyGateIgnoresANonGoFile(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "clean history\n")

	sweepWrite(t, filepath.Join(root, "docs", "note.md"), "See "+sweepTicketKey+" for the history.\n")
	sweepGit(t, root, "add", "-A")

	if err := checkTicketKeysInComments(commandCtx); err != nil {
		t.Errorf("the gate charged a Markdown file: %v", err)
	}
}

func TestRegexSweepAllReadsPastTheStagedChange(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	root := sweepFixtureRepo(t, "a dash "+sweepEmDash+" here\n")
	ctx := commandCtx

	sweepWrite(t, filepath.Join(root, "internal", "clean.go"),
		"package internal\n\nfunc Clean() int { return 2 }\n")
	sweepGit(t, root, "add", "-A")

	t.Setenv("SPARKWING_REGEX_SWEEP_ALL", "1")
	if err := checkEmDashes(ctx); err == nil {
		t.Fatal("the whole-tree audit missed an em dash outside the staged change")
	}
}

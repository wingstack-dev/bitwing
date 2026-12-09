package main

import (
	"bytes"
	"sort"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

// Help and discovery must expose the same visible routes.
func TestHelpMatchesRegisteredCommands(t *testing.T) {
	root := newRootCmd()

	want := map[string]bool{}
	for _, c := range root.Commands() {
		if !c.Hidden {
			want[c.Name()] = true
		}
	}

	got := helpListedCommands(t, root)

	for name := range want {
		if !got[name] {
			t.Errorf("command %q is registered and visible but missing from --help", name)
		}
	}
	for name := range got {
		if !want[name] {
			t.Errorf("command %q is listed in --help but is not a registered visible command", name)
		}
	}
	if t.Failed() {
		t.Logf("registered visible: %s", sortedBoolKeys(want))
		t.Logf("--help listed:      %s", sortedBoolKeys(got))
	}
}

// Extracts the names under the rendered root help's "Commands:" heading. The
// list ends at the first line that is not an indented command row.
func helpListedCommands(t *testing.T, root *cli.Command) map[string]bool {
	t.Helper()
	buf := &bytes.Buffer{}
	root.SetOut(buf)
	root.SetErr(buf)
	if err := root.ParseFlags([]string{"-o", "plain"}); err != nil {
		t.Fatal(err)
	}
	if err := root.Help(); err != nil {
		t.Fatalf("render root help: %v", err)
	}

	names := map[string]bool{}
	inCommands := false
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.TrimSpace(line) == "Commands:" {
			inCommands = true
			continue
		}
		if !inCommands {
			continue
		}
		if !strings.HasPrefix(line, "  ") || strings.TrimSpace(line) == "" {
			break
		}
		fields := strings.Fields(line)
		if len(fields) > 0 {
			names[fields[0]] = true
		}
	}
	if len(names) == 0 {
		t.Fatal("parsed no commands from --help output")
	}
	return names
}

func sortedBoolKeys(m map[string]bool) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, " ")
}

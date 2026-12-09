package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

func TestSurfaceSnapshotMatchesTheLiveCommandTree(t *testing.T) {
	want := liveCommandRows(t)
	got := committedCommandRows(t)

	for _, row := range diffRows(want, got) {
		t.Errorf("command %q is in the live tree but missing from .apisnapshot/cli.txt", row)
	}
	for _, row := range diffRows(got, want) {
		t.Errorf("command %q is in .apisnapshot/cli.txt but not in the live tree", row)
	}
	if t.Failed() {
		t.Log("regenerate with: bash bin/gen-surface.sh")
	}
}

func TestSurfaceSnapshotCoversLeafVerbsNotJustNouns(t *testing.T) {
	rows := committedCommandRows(t)

	var nested int
	for _, row := range rows {
		if strings.Contains(commandPath(row), " ") {
			nested++
		}
	}
	if nested < len(rows)/2 {
		t.Fatalf("only %d of %d snapshot rows are verbs under a noun; the snapshot has "+
			"narrowed back to top-level names and no longer guards the command tree", nested, len(rows))
	}

	// safety: verbs a rename would break silently, because no help output lists
	// them, or the caller is a fixed string in a gate rather than a human.
	for _, want := range []string{
		"tools surface",
		"ticket contract show",
		"tools resolve",
		"completion zsh",
		"chore scheduler run",
		"ticket stage complete",
		"finding add",
		"tools git commit",
		"ticket escalation raise",
	} {
		if !hasPath(rows, want) {
			t.Errorf("%q is missing from .apisnapshot/cli.txt", want)
		}
	}
}

func liveCommandRows(t *testing.T) []string {
	t.Helper()
	rows := commandRows(newRootCmd())
	if len(rows) == 0 {
		t.Fatal("the command surface holds no commands")
	}
	sort.Strings(rows)
	return rows
}

func committedCommandRows(t *testing.T) []string {
	t.Helper()
	path := filepath.Join("..", "..", "..", ".apisnapshot", "cli.txt")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var rows []string
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		rows = append(rows, line)
	}
	if len(rows) == 0 {
		t.Fatalf("%s holds no command rows", path)
	}
	sort.Strings(rows)
	return rows
}

func commandPath(r string) string {
	if i := strings.Index(r, ": "); i >= 0 {
		return r[:i]
	}
	return r
}

func hasPath(rows []string, path string) bool {
	for _, r := range rows {
		if commandPath(r) == path {
			return true
		}
	}
	return false
}

func diffRows(a, b []string) []string {
	in := make(map[string]bool, len(b))
	for _, r := range b {
		in[r] = true
	}
	var out []string
	for _, r := range a {
		if !in[r] {
			out = append(out, r)
		}
	}
	return out
}

func TestCommandRowsPreserveAliasesAndInheritedVisibility(t *testing.T) {
	root := &cli.Command{Use: "bitwing"}
	group := &cli.Command{Use: "tools", Hidden: true, Aliases: []string{"tool"}}
	group.AddCommand(&cli.Command{Use: "surface", Aliases: []string{"snapshot"}})
	root.AddCommand(group, &cli.Command{Use: "ticket", Aliases: []string{"t"}})
	want := []string{
		"t: alias of ticket",
		"ticket",
		"tool: hidden alias of tools",
		"tools: hidden",
		"tools snapshot: hidden alias of tools surface",
		"tools surface: hidden",
	}
	if got := commandRows(root); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestCommandDeclarationsHaveUniqueRoutes(t *testing.T) {
	var walk func(*cli.Command)
	walk = func(parent *cli.Command) {
		seen := map[string]bool{}
		for _, cmd := range parent.Commands() {
			for _, name := range append([]string{cmd.Name()}, cmd.Aliases...) {
				if name == "" || seen[name] {
					t.Errorf("%s has an empty or duplicate route %q", parent.CommandPath(), name)
				}
				seen[name] = true
			}
			walk(cmd)
		}
	}
	walk(newRootCmd())
}

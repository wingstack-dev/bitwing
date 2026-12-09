package main

import (
	"regexp"
	"strings"
	"testing"
)

var forAgentInvocationRE = regexp.MustCompile("`(bitwing [^`]+)`")

func TestForAgentBlock_InvocationsResolve(t *testing.T) {
	surface := newRootCmd()
	matches := forAgentInvocationRE.FindAllStringSubmatch(forAgentBlock, -1)
	if len(matches) == 0 {
		t.Fatal("no `bitwing ...` invocations found; the block or the matcher changed")
	}
	for _, m := range matches {
		inv := m[1]
		path, flags := foragentSplit(strings.Fields(inv)[1:])
		cmd, rest, _ := surface.Find(path)
		if cmd == surface || len(rest) > 0 {
			t.Errorf("%q: %v is not a command (nearest: %q); renamed or removed?", inv, path, cmd.CommandPath())
			continue
		}
		for _, f := range flags {
			if !docFlagDefined(cmd, f) {
				t.Errorf("%q: flag %q is not defined on %q", inv, f, cmd.CommandPath())
			}
		}
	}
}

func TestForAgentBlock_PreservesLeadAgentChoice(t *testing.T) {
	for _, want := range []string{
		"Immediate work may live in the conversation and Git history",
		"optional",
		"focused checks",
	} {
		if !strings.Contains(forAgentBlock, want) {
			t.Errorf("agent orientation does not preserve %q:\n%s", want, forAgentBlock)
		}
	}
	for _, removed := range []string{
		"Every change that leaves an artifact goes through a ticket",
		"Don't commit straight onto the default branch",
		"Paste into CLAUDE.md or AGENTS.md and commit",
		"ticket workon",
		"agent start",
		"drain-queue",
		"global bootstrap",
		"agent layer",
	} {
		if strings.Contains(forAgentBlock, removed) {
			t.Errorf("agent orientation still mandates removed workflow %q:\n%s", removed, forAgentBlock)
		}
	}
}

// foragentSplit separates a `bitwing`-stripped invocation into its subcommand path and
// flag tokens. Placeholders (<id>, "...") and flag values end the path.
func foragentSplit(args []string) (path, flags []string) {
	inPath := true
	for _, a := range args {
		switch {
		case inPath && !strings.HasPrefix(a, "-") && !foragentPlaceholder(a):
			path = append(path, a)
		case strings.HasPrefix(a, "-"):
			inPath = false
			flags = append(flags, a)
		default:
			inPath = false
		}
	}
	return path, flags
}

func foragentPlaceholder(s string) bool { return strings.ContainsAny(s, "<>\"") }

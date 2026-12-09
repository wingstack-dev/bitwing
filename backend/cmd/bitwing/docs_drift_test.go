package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

// Every `bitwing ...` invocation the bootstrap docs show must resolve to a real
// command whose flags exist.
func TestRepoDocs_InvocationsResolve(t *testing.T) {
	surface := newRootCmd()
	for _, doc := range []string{"README.md", "AGENTS.md"} {
		invs := readMarkdownInvocations(t, filepath.Join("..", "..", "..", doc))
		if len(invs) == 0 {
			t.Errorf("%s: no `bitwing ...` invocations found; the doc or the matcher changed", doc)
			continue
		}
		for _, inv := range invs {
			checkDocInvocation(t, surface, inv, doc)
		}
	}
}

// Durable instructions belong in AGENTS.md, never copied into a second file.
func TestClaudeImportsCanonicalAgentGuidance(t *testing.T) {
	path := filepath.Join("..", "..", "..", "CLAUDE.md")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if got := strings.TrimSpace(string(data)); got != "@AGENTS.md" {
		t.Errorf("CLAUDE.md = %q, want exact @AGENTS.md import", got)
	}
}

// Catches a Long still advertising a command that moved or was removed.
func TestHelpText_ExampleInvocationsResolve(t *testing.T) {
	surface := newRootCmd()
	checked := 0
	var walk func(*cli.Command)
	walk = func(c *cli.Command) {
		text := c.Long
		if c.Example != "" {
			text += "\n" + c.Example
		}
		for line := range strings.SplitSeq(text, "\n") {
			// safety: flush-left prose that happens to mention bitwing is not a command.
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				continue
			}
			norm := normalizeDocInvocation(line)
			if !strings.HasPrefix(norm, "bitwing ") {
				continue
			}
			checked++
			checkDocInvocation(t, surface, norm, c.CommandPath())
		}
		for _, child := range c.Commands() {
			walk(child)
		}
	}
	walk(surface)
	if checked == 0 {
		t.Error("no example invocations found in any Long; the matcher changed")
	}
}

func readMarkdownInvocations(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	shipped, err := shippedProse(string(data))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return markdownInvocations(shipped)
}

// Only shell and unlabelled fences are read: a source or data fence is not a
// command line, so a Go literal holding "bitwing something" must not demand a
// dispatch. Inline spans carry no language and are always read.
func markdownInvocations(md string) []string {
	var out []string
	inFence, fenceIsShell := false, false
	for line := range strings.SplitSeq(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inFence {
				inFence = false
				continue
			}
			inFence, fenceIsShell = true, shellFence(trimmed[3:])
			continue
		}
		if inFence {
			if !fenceIsShell {
				continue
			}
			if norm := normalizeDocInvocation(line); strings.HasPrefix(norm, "bitwing ") {
				out = append(out, norm)
			}
			continue
		}
		for _, m := range forAgentInvocationRE.FindAllStringSubmatch(line, -1) {
			out = append(out, normalizeDocInvocation(m[1]))
		}
	}
	return out
}

// An unlabelled fence counts, so the default stays strict.
func shellFence(info string) bool {
	switch strings.ToLower(strings.TrimSpace(info)) {
	case "", "sh", "bash", "zsh", "shell", "console", "terminal":
		return true
	}
	return false
}

var docQuotedSpanRE = regexp.MustCompile(`"[^"]*"`)

// Quoted values collapse to a placeholder because they may hide spaces and
// dashes that would misparse as flags.
func normalizeDocInvocation(line string) string {
	// safety: leading indent must go before the double-space cut, or an indented
	// example would be truncated to nothing at position zero.
	line = strings.TrimLeft(line, " \t")
	line = docQuotedSpanRE.ReplaceAllString(line, `""`)
	if i := strings.Index(line, "#"); i >= 0 {
		line = line[:i]
	}
	if i := strings.Index(line, "  "); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(cutShellSuffix(line))
}

// Each is matched with surrounding whitespace so a placeholder like <id> keeps
// its angle brackets.
var shellOperators = []string{" | ", " || ", " && ", " > ", " >> ", " ; ", " 2>", " $("}

// Truncating at the first shell operator keeps a redirect target out of the
// flag set: without it, `bitwing completion zsh > $(brew --prefix)/x` reports
// --prefix as an undefined flag of `completion zsh`.
func cutShellSuffix(line string) string {
	cut := len(line)
	for _, op := range shellOperators {
		if i := strings.Index(line, op); i >= 0 && i < cut {
			cut = i
		}
	}
	return line[:cut]
}

func checkDocInvocation(t *testing.T, surface *cli.Command, inv, source string) {
	t.Helper()
	path, flags := foragentSplit(strings.Fields(inv)[1:])
	if len(path) == 0 {
		return
	}
	cmd, rest, _ := surface.Find(path)
	if cmd == surface {
		t.Errorf("%s: %q: unknown command %q for \"bitwing\"", source, inv, path[0])
		return
	}
	// safety: under a group, Find's unconsumed tokens name a verb that does not
	// exist; on a leaf they are positional arguments, so the leaf's validator decides.
	if len(rest) > 0 {
		if len(cmd.Commands()) > 0 {
			t.Errorf("%s: %q: %v is not a command (nearest: %q); renamed or removed?", source, inv, path, cmd.CommandPath())
			return
		}
		if err := cmd.ValidateArgs(rest); err != nil {
			t.Errorf("%s: %q: %q does not accept %v: %v", source, inv, cmd.CommandPath(), rest, err)
			return
		}
	}
	if len(cmd.Commands()) > 0 {
		// safety: a group invocation interleaves its flags with a subcommand, so
		// flag attribution is ambiguous here.
		return
	}
	for _, f := range flags {
		if !docFlagDefined(cmd, f) {
			t.Errorf("%s: %q: flag %q is not defined on %q", source, inv, f, cmd.CommandPath())
		}
	}
}

func docFlagDefined(cmd *cli.Command, token string) bool {
	name, _, _ := strings.Cut(strings.TrimLeft(token, "-"), "=")
	if strings.HasPrefix(token, "--") {
		return cmd.Flags().Lookup(name) != nil
	}
	return name != "" && cmd.Flags().ShorthandLookup(name[:1]) != nil
}

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/docs"
	"github.com/wingstack-dev/bitwing/backend/internal/work"

	"github.com/spf13/pflag"
)

// removedStatuses are ticket lifecycle names Bitwing no longer accepts. They are
// listed rather than derived because nothing in the code remembers a removed
// value. "backlog" is absent because it is also ordinary English.
var removedStatuses = []string{"todo", "in_progress", "in_review"}

var removedStatusRE = regexp.MustCompile(`(?i)\b(` + strings.Join(removedStatuses, "|") + `)\b`)

func TestHelpText_NamesNoRemovedStatus(t *testing.T) {
	root := newRootCmd()
	walkCommands(root, func(c *cli.Command) {
		for label, text := range map[string]string{
			"Short":   c.Short,
			"Long":    c.Long,
			"Example": c.Example,
		} {
			for _, m := range removedTicketStatusMatches(text, strings.HasPrefix(c.CommandPath(), "bitwing workflow")) {
				t.Errorf("%s: %s names removed status %q; live statuses are %s",
					c.CommandPath(), label, m, strings.Join(work.TicketStatuses, ", "))
			}
		}
		for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
			fs.VisitAll(func(f *pflag.Flag) {
				for _, m := range removedTicketStatusMatches(f.Usage, strings.HasPrefix(c.CommandPath(), "bitwing workflow")) {
					t.Errorf("%s: --%s usage names removed status %q; live statuses are %s",
						c.CommandPath(), f.Name, m, strings.Join(work.TicketStatuses, ", "))
				}
			})
		}
	})
}

// TestSourceStrings_NameNoRemovedStatus covers what the help scan cannot see:
// error hints and printed lines are help too. Comments and _test.go files are
// skipped, the latter naming removed statuses legitimately.
func TestSourceStrings_NameNoRemovedStatus(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob package sources: %v", err)
	}
	fset := token.NewFileSet()
	scanned := 0
	for _, src := range sources {
		if strings.HasSuffix(src, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, src, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", src, err)
		}
		scanned++
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			for _, m := range removedTicketStatusMatches(lit.Value, filepath.Base(src) == "checklist.go") {
				t.Errorf("%s: string literal names removed status %q; live statuses are %s",
					fset.Position(lit.Pos()), m, strings.Join(work.TicketStatuses, ", "))
			}
			return true
		})
	}
	if scanned == 0 {
		t.Error("no package sources scanned; the glob changed")
	}
}

// TestHelpText_StatusFlagValuesAreLive requires every `--status <v>` / `-s <v>`
// in a help example to name a member of work.TicketStatuses.
func TestHelpText_StatusFlagValuesAreLive(t *testing.T) {
	root := newRootCmd()
	checked := 0
	walkCommands(root, func(c *cli.Command) {
		text := c.Long
		if c.Example != "" {
			text += "\n" + c.Example
		}
		for line := range strings.SplitSeq(text, "\n") {
			norm := normalizeDocInvocation(line)
			if !strings.HasPrefix(norm, "bitwing ") {
				continue
			}
			for _, v := range statusFlagValues(root, norm) {
				checked++
				if !slices.Contains(work.TicketStatuses, v) {
					t.Errorf("%s: %q passes status %q, which is not a live status (%s)",
						c.CommandPath(), norm, v, strings.Join(work.TicketStatuses, ", "))
				}
			}
		}
	})
	if checked == 0 {
		t.Error("no --status values found in any help example; the matcher changed")
	}
}

// TestRepoDocs_StatusFlagValuesAreLive applies the same check to the shipped
// markdown and the embedded pages.
func TestRepoDocs_StatusFlagValuesAreLive(t *testing.T) {
	root := newRootCmd()
	repoRoot := filepath.Join("..", "..", "..")
	repoMarkdown, err := filepath.Glob(filepath.Join(repoRoot, "docs", "*.md"))
	if err != nil {
		t.Fatalf("glob docs: %v", err)
	}
	repoMarkdown = append(repoMarkdown,
		filepath.Join(repoRoot, "README.md"), filepath.Join(repoRoot, "CLAUDE.md"))

	check := func(source string, invs []string) {
		for _, inv := range invs {
			for _, v := range statusFlagValues(root, inv) {
				if !slices.Contains(work.TicketStatuses, v) {
					t.Errorf("%s: %q passes status %q, which is not a live status (%s)",
						source, inv, v, strings.Join(work.TicketStatuses, ", "))
				}
			}
		}
	}
	for _, doc := range repoMarkdown {
		check(filepath.Base(doc), readMarkdownInvocations(t, doc))
	}
	for _, p := range docs.Pages() {
		shipped, err := shippedProse(p.Body)
		if err != nil {
			t.Fatalf("docs page %q: %v", p.Slug, err)
		}
		check("docs page "+p.Slug, markdownInvocations(shipped))
	}
}

// statusFlagValues pulls the values a normalized `bitwing ...` invocation passes
// to a ticket-status flag. It resolves against the command tree because -s is
// bound to other flags elsewhere and --status names two other enums, so only a
// flag advertising work.TicketStatuses counts. Placeholder values are skipped.
func statusFlagValues(root *cli.Command, inv string) []string {
	args := strings.Fields(inv)
	if len(args) < 2 {
		return nil
	}
	args = args[1:]
	path, _ := foragentSplit(args)
	cmd, _, err := root.Find(path)
	if err != nil {
		return nil
	}
	var out []string
	for i, a := range args {
		name, val, inline := strings.Cut(a, "=")
		if name != "--status" && name != "-s" {
			continue
		}
		if !isTicketStatusFlag(cmd, name == "-s") {
			continue
		}
		if !inline {
			if i+1 >= len(args) {
				continue
			}
			val = args[i+1]
		}
		if val == "" || strings.HasPrefix(val, "-") || foragentPlaceholder(val) {
			continue
		}
		out = append(out, val)
	}
	return out
}

// isTicketStatusFlag tells the ticket lifecycle enum apart from the agent and
// finding enums by the option list cli.Flag renders into the flag's usage.
func isTicketStatusFlag(cmd *cli.Command, shorthand bool) bool {
	for c := cmd; c != nil; c = c.Parent() {
		for _, fs := range []*pflag.FlagSet{c.Flags(), c.PersistentFlags()} {
			f := fs.Lookup("status")
			if shorthand {
				f = fs.ShorthandLookup("s")
			}
			if f != nil {
				return strings.Contains(f.Usage, strings.Join(work.TicketStatuses, ", "))
			}
		}
	}
	return false
}

func walkCommands(cmd *cli.Command, visit func(*cli.Command)) {
	visit(cmd)
	for _, sub := range cmd.Commands() {
		walkCommands(sub, visit)
	}
}

func removedTicketStatusMatches(text string, checklist bool) []string {
	matches := removedStatusRE.FindAllString(text, -1)
	if checklist {
		matches = slices.DeleteFunc(matches, func(status string) bool { return status == work.ChecklistStepInProgress })
	}
	return matches
}

func TestChecklistProgressDoesNotReintroduceRetiredTicketStates(t *testing.T) {
	text := "todo in_progress in_review"
	if got := removedTicketStatusMatches(text, false); len(got) != 3 {
		t.Fatalf("ticket scan: %v", got)
	}
	if got := removedTicketStatusMatches(text, true); !slices.Equal(got, []string{"todo", "in_review"}) {
		t.Fatalf("checklist scan: %v", got)
	}
}

package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
)

// Text between the markers describes intent; text outside describes shipped
// behavior. The exclusion is written down and checked rather than implied.
const (
	designRegionOpen  = "<!-- design:begin -->"
	designRegionClose = "<!-- design:end -->"
)

func TestDocsPages_InvocationsResolve(t *testing.T) {
	surface := newRootCmd()
	pages := docs.Pages()
	if len(pages) == 0 {
		t.Fatal("no docs embedded; this check reads nothing")
	}
	total := 0
	for _, p := range pages {
		shipped, err := shippedProse(p.Body)
		if err != nil {
			t.Fatalf("docs page %q: %v", p.Slug, err)
		}
		invs := markdownInvocations(shipped)
		total += len(invs)
		for _, inv := range invs {
			checkDocInvocation(t, surface, inv, "docs page "+p.Slug)
		}
	}
	if total == 0 {
		t.Error("no `bitwing ...` invocations across the whole set; the pages or the matcher changed")
	}
}

func TestEveryDocPageHasATitleAndBlurb(t *testing.T) {
	for _, p := range docs.Pages() {
		if p.Title == "" {
			t.Errorf("docs page %q has no `# ` heading, so the index shows it unnamed", p.Slug)
		}
		if p.Blurb == "" {
			t.Errorf("docs page %q has no paragraph under its heading to use as a blurb", p.Slug)
		}
	}
}

// A planned verb needs an intent page exempted from the check above; this fails
// first so the exemption cannot be forgotten.
func TestRootHelpDeclaresNoPlannedVerbs(t *testing.T) {
	root := newRootCmd()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("render root help: %v", err)
	}
	if strings.Contains(buf.String(), "Planned") {
		t.Error("the command list now advertises planned commands; give them an intent page " +
			"and exempt that slug from TestDocsPages_InvocationsResolve")
	}
}

func TestShippedProseDropsDesignRegionsAndRefusesUnbalancedMarkers(t *testing.T) {
	const begin, end = designRegionOpen, designRegionClose
	cases := []struct {
		name    string
		md      string
		want    string
		wantErr bool
	}{
		{"no markers keeps everything", "`bitwing inbox`", "`bitwing inbox`", false},
		{"region is dropped", "a\n" + begin + "\n`bitwing fly`\n" + end + "\nb", "a\nb", false},
		{"two regions are dropped", begin + "\nx\n" + end + "\nkeep\n" + begin + "\ny\n" + end, "keep", false},
		{"unclosed region is refused", "a\n" + begin + "\n`bitwing fly`", "", true},
		{"close without open is refused", "a\n" + end + "\nb", "", true},
		{"nested open is refused", begin + "\n" + begin + "\n" + end, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := shippedProse(tc.md)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("got %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// An invocation ends where the shell takes over: otherwise the redirect target of
// `... completion zsh > $(brew --prefix)/x` is read as a flag of `completion zsh`.
func TestNormalizeCutsAnInvocationAtTheShellsOperators(t *testing.T) {
	cases := []struct{ name, line, want string }{
		{"redirect and substitution", "bitwing completion zsh > $(brew --prefix)/x", "bitwing completion zsh"},
		{"append redirect", "bitwing log add >> notes.txt", "bitwing log add"},
		{"pipe", "bitwing completion fish | source", "bitwing completion fish"},
		{"pipe into a program", "bitwing ticket list | jq .", "bitwing ticket list"},
		{"and-list", "bitwing init && bitwing serve start", "bitwing init"},
		{"or-list", "bitwing serve status || bitwing serve start", "bitwing serve status"},
		{"stderr redirect", "bitwing agent beat 2>/dev/null", "bitwing agent beat"},
		{"a placeholder keeps its angle brackets", "bitwing ticket show -i <id>", "bitwing ticket show -i <id>"},
		{"a plain line is untouched", "bitwing ticket queue -o json", "bitwing ticket queue -o json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeDocInvocation(tc.line); got != tc.want {
				t.Errorf("normalize(%q) = %q, want %q", tc.line, got, tc.want)
			}
		})
	}
}

func TestInvocationMatcherReadsCommandsAndIgnoresProse(t *testing.T) {
	cases := []struct {
		name string
		md   string
		want []string
	}{
		{"shell fence", "```sh\nbitwing ticket queue\n```", []string{"bitwing ticket queue"}},
		{"unlabelled fence is read as commands", "```\nbitwing inbox\n```", []string{"bitwing inbox"}},
		{"inline span", "Run `bitwing inbox` first.", []string{"bitwing inbox"}},
		{"prose mention is not an invocation", "the bitwing dashboard shows the board", nil},
		{"heading mention is not an invocation", "## bitwing status", nil},
		{"colon is not an invocation", "`bitwing: binary is 1 commit behind`", nil},
		{"go fence is source, not commands", "```go\nprobe := \"bitwing ticket queue\"\n```", nil},
		{"json fence is data, not commands", "```json\n{\"cmd\": \"bitwing inbox\"}\n```", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := markdownInvocations(tc.md)
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Documentation checks must reject unknown commands, flags and positionals.
func TestInvocationCheckRejectsAnUnrealCommandOrFlag(t *testing.T) {
	surface := newRootCmd()
	cases := []struct{ name, inv string }{
		{"unknown verb under a group", "bitwing ticket frobnicate"},
		{"unknown top-level command", "bitwing frobnicate"},
		{"undefined flag on a real command", "bitwing inbox --frobnicate"},
		{"positional a NoArgs command refuses", "bitwing inbox frobnicate"},
		{"undefined flag on a dispatched command", "bitwing tools surface --frobnicate"},
		{"positional a dispatched command refuses", "bitwing tools surface frobnicate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := &testing.T{}
			checkDocInvocation(probe, surface, tc.inv, "probe")
			if !probe.Failed() {
				t.Errorf("%q passed the check; it names something the binary does not answer", tc.inv)
			}
		})
	}
}

func TestInvocationCheckAcceptsADispatchedCommand(t *testing.T) {
	surface := newRootCmd()
	for _, inv := range []string{
		"bitwing tools surface",
		"bitwing tools surface -o plain",
		"bitwing tools surface --output json",
	} {
		probe := &testing.T{}
		checkDocInvocation(probe, surface, inv, "probe")
		if probe.Failed() {
			t.Errorf("%q failed the check; the dispatched command is not visible to it", inv)
		}
	}
}

// shippedProse errors on an unbalanced marker rather than silently widening the exclusion.
func shippedProse(md string) (string, error) {
	var kept []string
	inDesign := false
	for _, line := range strings.Split(md, "\n") {
		switch strings.TrimSpace(line) {
		case designRegionOpen:
			if inDesign {
				return "", fmt.Errorf("%s opened inside a design region already open", designRegionOpen)
			}
			inDesign = true
			continue
		case designRegionClose:
			if !inDesign {
				return "", fmt.Errorf("%s with no design region open", designRegionClose)
			}
			inDesign = false
			continue
		}
		if !inDesign {
			kept = append(kept, line)
		}
	}
	if inDesign {
		return "", fmt.Errorf("%s is never closed by %s", designRegionOpen, designRegionClose)
	}
	return strings.Join(kept, "\n"), nil
}

func TestDocsReportAndAttributionContracts(t *testing.T) {
	for slug, phrases := range map[string][]string{
		"overview":          {"Sec-Fetch-Site: cross-site", "listening port", "1 MiB", "10-second", "CLI requests need no browser headers"},
		"contracts":         {"--author", "BITWING_AGENT", "USER", "unknown", "unknown subcommand", "ticket ack"},
		"delivery-profiles": {"Nested headings and fenced code", "Duplicate section names", "empty `--body`", "--author", "first recorded reason"},
	} {
		page, ok := docs.Find(slug)
		if !ok {
			t.Fatalf("missing docs page %s", slug)
		}
		for _, phrase := range phrases {
			if !strings.Contains(page.Body, phrase) {
				t.Errorf("%s missing contract %q", slug, phrase)
			}
		}
	}
}

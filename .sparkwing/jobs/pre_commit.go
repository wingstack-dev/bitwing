package jobs

import (
	"bytes"
	"context"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sparkwing-dev/sparkwing/sparkwing"

	"github.com/sparkwing-dev/sparks-core/checks"
)

// PreCommit provides broad local verification with deterministic checks. It is
// bound to the pre_commit trigger, so an installed hook runs it on every commit.
type PreCommit struct{ sparkwing.Base }

func (PreCommit) ShortHelp() string {
	return "Broad local verification: dashboard typecheck, format, vet, build, test, lint, changelog, surface, em-dash, tracker-ID and ticket-key sweeps"
}

func (PreCommit) Help() string {
	return "Runs gofmt over the tree, installs pinned dashboard tools and locked dependencies before typechecking TSX, and runs go vet / go build / go test / golangci-lint in every committed Go module (backend/ and .sparkwing/), the versioning gates (bin/check-changelog.sh + bin/check-surface.sh, see VERSIONING.md), plus three checks over the staged change: no em dashes, no internal tracker IDs (IMP-/SDK-/LOCAL-/RUN-/ORG-/REG-/TOD-), and no numbered BW- key inside a Go comment (a comment naming the key format writes BW-<n>; string literals such as help examples stay legal). Set SPARKWING_REGEX_SWEEP_ALL=1 to sweep the whole tree for all three instead. Lint uses origin/main's merge base when available, otherwise reports and runs full-scope lint."
}

func (PreCommit) Examples() []sparkwing.Example {
	return []sparkwing.Example{
		{Comment: "Run broad local verification", Command: "sparkwing run pre-commit"},
	}
}

func (p *PreCommit) Plan(_ context.Context, plan *sparkwing.Plan, _ sparkwing.NoInputs, rc sparkwing.RunContext) error {
	sparkwing.Job(plan, rc.Pipeline, p).Cache(
		sparkwing.Dir(frontendToolRelativeDir(), sparkwing.KeyFromFile("frontend/pnpm-lock.yaml")),
	)
	return nil
}

// Work orders the chain cheapest-first so the first failure stops the run.
// Measured: gofmt 0.2s, changelog 0.05s, surface 0.01s, ledger-gen 0.2s, vet 0.6s, build 1.4s,
// test ~50s, lint 3.6s warm but 33s cold -- lint is placed on the cold number
// because a fresh worktree pays it. The two regex sweeps stay parallel: nothing
// downstream waits on them.
func (p *PreCommit) Work(w *sparkwing.Work) (*sparkwing.WorkStep, error) {
	gofmtStep := sparkwing.Step(w, "gofmt", runGofmt)
	commentsStep := sparkwing.Step(w, "comments", checkComments).Needs(gofmtStep)
	changelogStep := sparkwing.Step(w, "changelog", checkChangelog).Needs(commentsStep)
	surfaceStep := sparkwing.Step(w, "surface", checkSurface).Needs(changelogStep)
	ledgerGenStep := sparkwing.Step(w, "ledger-gen", checkLedgerGen).Needs(surfaceStep)
	frontendStep := sparkwing.Step(w, "frontend-install", prepareFrontend).Needs(ledgerGenStep)
	typecheckStep := sparkwing.Step(w, "frontend-typecheck", runFrontendTypecheck).Needs(frontendStep)
	vetStep := sparkwing.Step(w, "vet", runVet).Needs(typecheckStep)
	buildStep := sparkwing.Step(w, "build", runBuild).Needs(vetStep)
	testStep := sparkwing.Step(w, "test", runTest).Needs(buildStep)
	sparkwing.Step(w, "lint", lintAllModules).Needs(testStep)
	sparkwing.Step(w, "em-dashes", checkEmDashes)
	sparkwing.Step(w, "tracker-ids", checkTrackerIDs)
	sparkwing.Step(w, "ticket-keys", checkTicketKeysInComments)
	return nil, nil
}

func runGofmt(ctx context.Context) error {
	return sparkwing.Bash(ctx, `gofmt -l .`).MustBeEmpty("files need formatting")
}

// commentGatePaths names every first-party Go tree, resolved by checks.Comments
// against sparkwing.WorkDir() = the repo root, not .sparkwing/.
var commentGatePaths = []string{"backend", ".sparkwing"}

// checkComments fails on body comments that carry no why-tag. See the
// comment policy in the ways-of-working standards.
func checkComments(ctx context.Context) error {
	return checks.Comments(ctx, commentGatePaths...)
}

// checkChangelog fails when a covered stability surface changed without a
// CHANGELOG [Unreleased] entry. See bin/check-changelog.sh.
func checkChangelog(ctx context.Context) error {
	_, err := sparkwing.Bash(ctx, "bash bin/check-changelog.sh").Run()
	return err
}

// checkSurface fails when the bitwingconfig shapes or the top-level command list
// changed without a regenerated snapshot. See bin/check-surface.sh.
func checkSurface(ctx context.Context) error {
	_, err := sparkwing.Bash(ctx, "bash bin/check-surface.sh").Run()
	return err
}

// checkLedgerGen fails when the generated ledger client or server dispatch no
// longer matches the Ledger interface. See cmd/ledgergen.
func checkLedgerGen(ctx context.Context) error {
	_, err := sparkwing.Bash(ctx, "go -C backend run ./cmd/ledgergen -dir internal/ledger -check").Run()
	return err
}

// Checking only .sparkwing/ would prove nothing: sparkwing compiles the pipeline
// module before it can run this gate at all.
func runVet(ctx context.Context) error {
	return forEachModuleDir(ctx, "go vet", "go vet ./...", nil)
}

func runBuild(ctx context.Context) error {
	return forEachModuleDir(ctx, "go build", "go build ./...", nil)
}

func runTest(ctx context.Context) error {
	return forEachModuleDir(ctx, "go test", "go test -p 4 ./...", nil)
}

var trackerIDPattern = regexp.MustCompile(`\b(IMP|SDK|LOCAL|RUN|ORG|REG|TOD)-[0-9]+\b`)

func checkEmDashes(ctx context.Context) error {
	files, err := regexCheckFiles(ctx)
	if err != nil {
		return err
	}
	root := regexCheckRoot()
	var bad []string
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil || len(data) == 0 {
			continue
		}
		// safety: binaries can contain bytes matching the em-dash sequence by chance.
		head := data
		if len(head) > 8192 {
			head = head[:8192]
		}
		if bytes.IndexByte(head, 0) >= 0 {
			continue
		}
		if bytes.Contains(data, []byte("\u2014")) {
			bad = append(bad, f)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	for _, f := range bad {
		sparkwing.Info(ctx, "  em dash in: %s", f)
	}
	return fmt.Errorf("em dashes in %d file(s)", len(bad))
}

func checkTrackerIDs(ctx context.Context) error {
	files, err := regexCheckFiles(ctx)
	if err != nil {
		return err
	}
	root := regexCheckRoot()
	var bad []string
	for _, f := range files {
		if f == "CHANGELOG.md" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil || len(data) == 0 {
			continue
		}
		// safety: binaries can match the tracker-ID pattern by chance.
		head := data
		if len(head) > 8192 {
			head = head[:8192]
		}
		if bytes.IndexByte(head, 0) >= 0 {
			continue
		}
		if trackerIDPattern.Match(data) {
			bad = append(bad, f)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	for _, f := range bad {
		sparkwing.Info(ctx, "  tracker ID in: %s", f)
	}
	return fmt.Errorf("tracker IDs in %d file(s)", len(bad))
}

// regexCheckFiles returns the staged change, so a commit is never charged for
// content it did not touch. tickets/ and archive/ are exempt because historical
// content may carry whatever style it was written with.
//
// Set SPARKWING_REGEX_SWEEP_ALL=1 for the whole-tree audit.
func regexCheckFiles(ctx context.Context) ([]string, error) {
	list := `git diff --cached --name-only --diff-filter=ACMR`
	if os.Getenv("SPARKWING_REGEX_SWEEP_ALL") != "" {
		list = "git ls-files"
	}
	all, err := sparkwing.Bash(ctx, list).Lines()
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, f := range all {
		if f == "" {
			continue
		}
		if strings.HasPrefix(f, "tickets/") || strings.HasPrefix(f, "archive/") {
			continue
		}
		out = append(out, f)
	}
	return out, nil
}

// ticketKeyPattern matches a numbered bitwing key in either case, because the
// branch convention spells it bw-<n>. The unnumbered placeholder BW-<n> does
// not match, which is how a comment names the key format without pointing at a
// ticket.
var ticketKeyPattern = regexp.MustCompile(`(?i)\bBW-[0-9]+\b`)

// checkTicketKeysInComments fails on a bitwing key inside a Go comment. Commit
// trailers are the one home for ticket keys: a comment pointing at a ticket
// rots as soon as the work moves on, while a key inside a string literal is
// help text a user reads and stays legal.
func checkTicketKeysInComments(ctx context.Context) error {
	files, err := regexCheckFiles(ctx)
	if err != nil {
		return err
	}
	root := regexCheckRoot()
	var bad, unread []string
	for _, f := range files {
		if !strings.HasSuffix(f, ".go") {
			continue
		}
		hits, err := ticketKeysInComments(filepath.Join(root, f))
		if err != nil {
			unread = append(unread, fmt.Sprintf("%s: %v", f, err))
			continue
		}
		for _, h := range hits {
			bad = append(bad, fmt.Sprintf("%s:%d: %s", f, h.line, h.text))
		}
	}
	for _, b := range bad {
		sparkwing.Info(ctx, "  ticket key in comment: %s", b)
	}
	for _, u := range unread {
		sparkwing.Info(ctx, "  could not read: %s", u)
	}
	// safety: a file the check could not parse is unjudged, so passing would
	// report health the check never established.
	if len(unread) > 0 {
		return fmt.Errorf("%d Go file(s) could not be parsed, so this check reached no verdict on them; %d ticket key(s) found in the rest", len(unread), len(bad))
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("%d ticket key(s) in Go comments; keys live in commit trailers, and a comment naming the key format writes BW-<n>", len(bad))
}

type commentHit struct {
	line int
	text string
}

// ticketKeysInComments parses rather than greps so a key inside a string
// literal, where help and examples legitimately carry one, never matches.
func ticketKeysInComments(path string) ([]commentHit, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var hits []commentHit
	for _, group := range file.Comments {
		for _, c := range group.List {
			for i, line := range strings.Split(c.Text, "\n") {
				if !ticketKeyPattern.MatchString(line) {
					continue
				}
				hits = append(hits, commentHit{
					line: fset.Position(c.Slash).Line + i,
					text: strings.TrimSpace(line),
				})
			}
		}
	}
	return hits, nil
}

func regexCheckRoot() string {
	r := sparkwing.WorkDir()
	if r == "" {
		r = "."
	}
	return r
}

func init() {
	sparkwing.Register("PreCommit", func() sparkwing.Pipeline[sparkwing.NoInputs] { return &PreCommit{} })
}

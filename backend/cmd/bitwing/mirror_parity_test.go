package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/app"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/config"
)

// A handler claims field parity with a CLI command by carrying this directive in
// its doc comment, followed by the command path:
//
//	//bitwing:mirrors ticket show
//
// A key one side carries and the other does not is a failure unless a companion
// directive names it and says why:
//
//	//bitwing:mirrors-except escalation: reason
//
// The comparison reaches the top-level field names of each surface and no
// deeper: two surfaces that agree on `blocks` may still put different objects
// under it. Nesting is left out because every nested type change would land here
// as noise, so a claim checked by this gate is a claim about field names. Names
// are also unioned across a stream, so a key one record carries covers for its
// absence from another. An exception's reason is one line, because gofmt moves a
// directive to the end of its comment group and would orphan a second.
const (
	mirrorsDirective = "//bitwing:mirrors"
	exceptDirective  = "//bitwing:mirrors-except"
)

const handlerPackageDir = "../../internal/app"

// mirrorFixture says how to exercise one pair against the seeded ledger: the CLI
// arguments after the command path, and the request path filling the route's
// parameters. It carries no expectation of the result.
type mirrorFixture struct {
	args []string
	path string
}

var mirrorFixtures = map[string]mirrorFixture{
	"ticket show": {args: []string{"-i", "BW-1", "-o", "json"}, path: "/api/work/tickets/BW-1"},
	"group show":  {args: []string{"-g", "G-1", "-o", "json"}, path: "/api/work/groups/G-1"},
}

type mirrorClaim struct {
	handler  string
	command  string
	position string
	excepted map[string]string
}

type routeSpec struct {
	method string
	path   string
}

// A field added to a handler and forgotten on the CLI it claims to mirror, or
// the reverse, fails here rather than reaching an operator as a wrong answer.
func TestMirroredHandlersMatchTheirCLICommand(t *testing.T) {
	claims := mirrorClaims(t)
	if len(claims) == 0 {
		t.Fatal("no handler declares a mirror; the gate would pass vacuously")
	}
	routes, duplicated := registeredRoutes(t)
	root := newRootCmd()

	ledger := seedMirrorLedger(t)
	server := mirrorServer(t, ledger)

	for _, claim := range claims {
		t.Run(claim.command, func(t *testing.T) {
			fixture, ok := mirrorFixtures[claim.command]
			if !ok {
				t.Fatalf("%s claims to mirror %q, which no fixture in mirrorFixtures exercises;"+
					" add one so the claim is checked rather than asserted", claim.position, claim.command)
			}
			if _, _, err := root.Find(strings.Fields(claim.command)); err != nil {
				t.Fatalf("%s declares a mirror of `bitwing %s`, which is not a registered command: %v",
					claim.position, claim.command, err)
			}
			if duplicated[claim.handler] {
				t.Fatalf("%s declares a mirror, but buildRouter registers more than one route for %s,"+
					" so the gate cannot choose a request path", claim.position, claim.handler)
			}
			route, ok := routes[claim.handler]
			if !ok {
				t.Fatalf("%s declares a mirror but buildRouter registers no route for it", claim.position)
			}
			if route.method != http.MethodGet {
				t.Fatalf("%s declares a mirror on a %s route; the gate reads GET routes only",
					claim.position, route.method)
			}
			if !routePattern(route.path).MatchString(fixture.path) {
				t.Fatalf("fixture path %q does not match the route %s %q registered for %s",
					fixture.path, route.method, route.path, claim.handler)
			}

			cliKeys := jsonKeys(t, runMirrorCLI(t, root, claim.command, fixture.args))
			apiKeys := jsonKeys(t, getMirrorAPI(t, server, fixture.path))

			for key := range cliKeys {
				if apiKeys[key] {
					continue
				}
				if _, excused := claim.excepted[key]; excused {
					continue
				}
				t.Errorf("`bitwing %s` emits %q and %s %s does not; add the field or record why with %s %s: <reason>",
					claim.command, key, route.method, route.path, exceptDirective, key)
			}
			for key := range apiKeys {
				if cliKeys[key] {
					continue
				}
				if _, excused := claim.excepted[key]; excused {
					continue
				}
				t.Errorf("%s %s emits %q and `bitwing %s` does not; add the field or record why with %s %s: <reason>",
					route.method, route.path, key, claim.command, exceptDirective, key)
			}
			for key := range claim.excepted {
				if cliKeys[key] != apiKeys[key] {
					continue
				}
				t.Errorf("%s excuses %q, but both surfaces now agree on it; delete the exception",
					claim.position, key)
			}
		})
	}

	for command := range mirrorFixtures {
		claimed := false
		for _, claim := range claims {
			claimed = claimed || claim.command == command
		}
		if !claimed {
			t.Errorf("mirrorFixtures exercises %q, which no handler claims to mirror; delete the fixture", command)
		}
	}
}

// mirrorClaims reads every directive out of the handler package. A prose comment
// that names a bitwing command as a mirror without the directive fails here, so
// the claim cannot be made without being checked.
func mirrorClaims(t *testing.T) []mirrorClaim {
	t.Helper()
	fset := token.NewFileSet()
	sources, err := filepath.Glob(filepath.Join(handlerPackageDir, "*.go"))
	if err != nil {
		t.Fatalf("list %s: %v", handlerPackageDir, err)
	}
	files := []*ast.File{}
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, source, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", source, err)
		}
		files = append(files, parsed)
	}
	if len(files) == 0 {
		t.Fatalf("parsed no sources under %s", handlerPackageDir)
	}

	claims, problems := collectMirrorClaims(fset, files)
	for _, problem := range problems {
		t.Error(problem)
	}
	return claims
}

// collectMirrorClaims is the pure half of the reader, so its refusals can be
// exercised against synthetic source instead of by damaging the real handlers.
func collectMirrorClaims(fset *token.FileSet, files []*ast.File) ([]mirrorClaim, []string) {
	claims := []mirrorClaim{}
	problems := []string{}
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Doc == nil {
				continue
			}
			start := fset.Position(fn.Doc.Pos())
			position := filepath.Base(start.Filename) + ":" + strconv.Itoa(start.Line)
			claim, declared, found := parseMirrorClaim(fn, position)
			problems = append(problems, found...)
			if declared {
				claims = append(claims, claim)
				continue
			}
			if prose := parityProse(fn.Doc); prose != "" {
				problems = append(problems, fmt.Sprintf(
					"%s claims parity with the CLI in prose (%q) and declares no %s directive,"+
						" so nothing checks it; declare the mirror or reword the comment",
					position, prose, mirrorsDirective))
			}
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Doc == nil {
				continue
			}
			prose := parityProse(gen.Doc)
			if prose == "" {
				continue
			}
			start := fset.Position(gen.Doc.Pos())
			problems = append(problems, fmt.Sprintf(
				"%s:%d claims parity with the CLI on a declaration (%q); a claim is only checkable"+
					" on the handler that serves it, so move it there and declare the mirror",
				filepath.Base(start.Filename), start.Line, prose))
		}
	}
	sort.Slice(claims, func(i, j int) bool { return claims[i].command < claims[j].command })
	sort.Strings(problems)
	return claims, problems
}

func parseMirrorClaim(fn *ast.FuncDecl, position string) (mirrorClaim, bool, []string) {
	claim := mirrorClaim{handler: fn.Name.Name, position: position, excepted: map[string]string{}}
	problems := []string{}
	declared := false
	for _, comment := range fn.Doc.List {
		switch {
		case strings.HasPrefix(comment.Text, exceptDirective):
			key, reason, found := strings.Cut(strings.TrimPrefix(comment.Text, exceptDirective), ":")
			if !found || strings.TrimSpace(reason) == "" {
				problems = append(problems, fmt.Sprintf(
					"%s excuses %q without a reason", position, strings.TrimSpace(key)))
				continue
			}
			claim.excepted[strings.TrimSpace(key)] = strings.TrimSpace(reason)
		case strings.HasPrefix(comment.Text, mirrorsDirective):
			if declared {
				problems = append(problems, fmt.Sprintf(
					"%s declares more than one mirror; one handler mirrors one command", position))
			}
			claim.command = strings.TrimSpace(strings.TrimPrefix(comment.Text, mirrorsDirective))
			declared = true
		}
	}
	if declared && claim.command == "" {
		problems = append(problems, fmt.Sprintf("%s declares a mirror without naming a command", position))
	}
	if !declared && len(claim.excepted) > 0 {
		problems = append(problems, fmt.Sprintf("%s excuses fields for a mirror it does not declare", position))
	}
	return claim, declared, problems
}

// parityProse returns the doc text that claims one surface matches the CLI, or
// empty when it makes no such claim. The group is joined first, so a claim that
// wraps across two lines is still one claim.
func parityProse(doc *ast.CommentGroup) string {
	parts := make([]string, 0, len(doc.List))
	for _, comment := range doc.List {
		parts = append(parts, strings.TrimSpace(strings.TrimPrefix(comment.Text, "//")))
	}
	text := strings.Join(parts, " ")
	lower := strings.ToLower(text)
	sameness := strings.Contains(lower, "mirror") || strings.Contains(lower, "same")
	names := strings.Contains(lower, "cli") || strings.Contains(lower, "bitwing ")
	if sameness && names {
		return strings.TrimSpace(text)
	}
	return ""
}

// registeredRoutes reads buildRouter so the gate learns a handler's method and
// path from the router rather than from a second copy in a test.
func registeredRoutes(t *testing.T) (map[string]routeSpec, map[string]bool) {
	t.Helper()
	fset := token.NewFileSet()
	sources, err := filepath.Glob(filepath.Join(handlerPackageDir, "*.go"))
	if err != nil {
		t.Fatalf("list %s: %v", handlerPackageDir, err)
	}

	routes := map[string]routeSpec{}
	duplicated := map[string]bool{}
	var walk func(node ast.Node, prefix string)
	walk = func(node ast.Node, prefix string) {
		ast.Inspect(node, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			path, ok := stringLiteral(call.Args[0])
			if !ok {
				return true
			}
			if sel.Sel.Name != "HandleFunc" {
				return true
			}
			method, path, ok := strings.Cut(path, " ")
			if !ok {
				return true
			}
			wrapped, ok := call.Args[1].(*ast.CallExpr)
			if !ok || len(wrapped.Args) != 1 {
				return true
			}
			handler, ok := wrapped.Args[0].(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if _, seen := routes[handler.Sel.Name]; seen {
				duplicated[handler.Sel.Name] = true
			}
			routes[handler.Sel.Name] = routeSpec{method: method, path: prefix + path}
			return true
		})
	}
	for _, source := range sources {
		if strings.HasSuffix(source, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, source, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", source, err)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "buildRouter" {
				walk(fn.Body, "")
			}
		}
	}

	if len(routes) == 0 {
		t.Fatal("parsed no routes from buildRouter")
	}
	return routes, duplicated
}

func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

// safety: fixture paths must belong to their declared route rather than silently requesting another.
func routePattern(path string) *regexp.Regexp {
	escaped := regexp.QuoteMeta(path)
	escaped = regexp.MustCompile(`\\\{[^/]+?\\\}`).ReplaceAllString(escaped, `[^/]+`)
	return regexp.MustCompile("^" + escaped + "$")
}

// seedMirrorLedger fills one temporary database with a row for every mirrored
// pair. Every optional field of every mirrored response is populated, because a
// field both surfaces leave empty is a field the comparison cannot see.
func seedMirrorLedger(t *testing.T) string {
	t.Helper()
	useTempWorkDB(t)

	const body = "## Summary\nA seeded ticket.\n\n## What\nCarry every optional field.\n\n## Why\nAn omitted field is a field the comparison cannot see.\n"
	mustRunCLI(t, ticketCmd(), "create", "-t", "Mirrored ticket", "-b", body, "-p", "P1",
		"-r", "bitwing", "-l", "parity", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "Blocked by the first", "-b", body, "-o", "plain")
	mustRunCLI(t, ticketCmd(), "create", "-t", "Blocking the first", "-b", body, "-o", "plain")
	mustRunCLI(t, ticketCmd(), "comment", "-i", "BW-1", "-m", "a comment", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "link", "-i", "BW-1", "--blocks", "BW-2", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "link", "-i", "BW-3", "--blocks", "BW-1", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "link", "-i", "BW-1", "--relates", "BW-2", "-o", "plain")
	mustRunCLI(t, ticketCmd(), "ext", "set", "-i", "BW-1", "--ns", "parity",
		"--data", `{"run":"seed"}`, "-o", "plain")
	mustRunCLI(t, escalationCmd(), "raise", "-i", "BW-1", "-m", "which way?", "-o", "plain")

	mustRunCLI(t, groupCmd(), "create", "-t", "Mirrored group", "-d", "description", "-o", "plain")
	mustRunCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "BW-1", "-o", "plain")

	mustRunCLI(t, findingCmd(), "add", "-k", "drift", "-m", "a finding", "-r", "bitwing",
		"-l", "parity", "-i", "BW-1", "--severity", "high", "--source", "parity-gate", "-o", "plain")

	mustRunCLI(t, activityCmd(), "add", "-k", "note", "-m", "an activity", "-i", "BW-1",
		"--commit", "abc1234", "--group", "G-1", "-o", "plain")

	return os.Getenv("BITWING_DB")
}

func mirrorServer(t *testing.T, database string) http.Handler {
	t.Helper()
	server, err := app.NewServer(context.Background(), config.Config{DatabasePath: database})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	return server.Handler()
}

func runMirrorCLI(t *testing.T, root *cli.Command, command string, args []string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(append(strings.Fields(command), args...))
	if err := root.Execute(); err != nil {
		t.Fatalf("bitwing %s: %v\n%s", command, err, errOut.String())
	}
	return out.String()
}

func getMirrorAPI(t *testing.T, handler http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d\n%s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// jsonKeys unions the field names of every top-level object, so an array, a
// single object and an NDJSON stream all reduce to the set of keys a consumer
// can read.
func jsonKeys(t *testing.T, blob string) map[string]bool {
	t.Helper()
	keys := map[string]bool{}
	decoder := json.NewDecoder(strings.NewReader(blob))
	for {
		var value any
		if err := decoder.Decode(&value); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("decode response: %v\n%s", err, blob)
		}
		collectKeys(value, keys)
	}
	if len(keys) == 0 {
		t.Fatalf("response carries no fields, so the comparison would pass vacuously:\n%s", blob)
	}
	return keys
}

func collectKeys(value any, keys map[string]bool) {
	switch typed := value.(type) {
	case map[string]any:
		for key := range typed {
			keys[key] = true
		}
	case []any:
		for _, element := range typed {
			collectKeys(element, keys)
		}
	}
}

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// The reader is what makes the claim unskippable, so each of its refusals is
// exercised here rather than by damaging a real handler.
func TestMirrorClaimReaderRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   string
	}{
		{
			name: "prose claim without a directive",
			source: `// handleThing mirrors ` + "`bitwing thing list`" + ` exactly.
func handleThing() {}`,
			want: "declares no //bitwing:mirrors directive",
		},
		{
			name: "parity claim on a type declaration",
			source: `// approvalState mirrors the JSON the bitwing ticket approvals CLI emits.
type approvalState struct{}`,
			want: "move it there and declare the mirror",
		},
		{
			name: "parity claim that wraps across two lines",
			source: `// handleThing returns the same fields as
// ` + "`bitwing thing list`" + `.
func handleThing() {}`,
			want: "claims parity with the CLI in prose",
		},
		{
			name: "exception without a reason",
			source: `//bitwing:mirrors thing list
//bitwing:mirrors-except total
func handleThing() {}`,
			want: `excuses "total" without a reason`,
		},
		{
			name: "exception on a handler that declares no mirror",
			source: `//bitwing:mirrors-except total: a reason
func handleThing() {}`,
			want: "excuses fields for a mirror it does not declare",
		},
		{
			name: "two mirrors on one handler",
			source: `//bitwing:mirrors thing list
//bitwing:mirrors other list
func handleThing() {}`,
			want: "declares more than one mirror",
		},
		{
			name: "directive naming no command",
			source: `//bitwing:mirrors 
func handleThing() {}`,
			want: "without naming a command",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, problems := collectMirrorClaims(parseHandlerSource(t, tc.source))
			if !strings.Contains(strings.Join(problems, "\n"), tc.want) {
				t.Fatalf("problems = %v, want one containing %q", problems, tc.want)
			}
		})
	}
}

func TestMirrorClaimReaderAcceptsADeclaredPair(t *testing.T) {
	claims, problems := parseClaims(t, `//bitwing:mirrors thing list
//bitwing:mirrors-except total: the CLI closes its stream with a count.
func handleThing() {}`)
	if len(problems) != 0 {
		t.Fatalf("problems = %v, want none", problems)
	}
	if len(claims) != 1 || claims[0].command != "thing list" || claims[0].handler != "handleThing" {
		t.Fatalf("claims = %+v", claims)
	}
	if claims[0].excepted["total"] == "" {
		t.Fatalf("exception reason was dropped: %+v", claims[0])
	}
}

func TestRoutePatternMatchesOnlyItsOwnRoute(t *testing.T) {
	pattern := routePattern("/api/work/tickets/{key}")
	if !pattern.MatchString("/api/work/tickets/BW-1") {
		t.Error("a filled parameter should match its route")
	}
	for _, path := range []string{"/api/work/tickets", "/api/work/tickets/BW-1/report", "/api/work/groups/G-1"} {
		if pattern.MatchString(path) {
			t.Errorf("%q matched a route it does not belong to", path)
		}
	}
}

func TestJSONKeysUnionsEveryTopLevelObject(t *testing.T) {
	keys := jsonKeys(t, "{\"id\":1,\"kind\":\"row\"}\n{\"kind\":\"summary\",\"total\":1}\n")
	for _, want := range []string{"id", "kind", "total"} {
		if !keys[want] {
			t.Errorf("key %q missing from %v", want, keys)
		}
	}
	if arrayKeys := jsonKeys(t, `[{"id":1},{"status":"open"}]`); !arrayKeys["id"] || !arrayKeys["status"] {
		t.Errorf("array keys = %v", arrayKeys)
	}
}

func parseClaims(t *testing.T, source string) ([]mirrorClaim, []string) {
	t.Helper()
	return collectMirrorClaims(parseHandlerSource(t, source))
}

func parseHandlerSource(t *testing.T, source string) (*token.FileSet, []*ast.File) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "handlers.go", "package app\n\n"+source+"\n", parser.ParseComments)
	if err != nil {
		t.Fatalf("parse synthetic source: %v", err)
	}
	return fset, []*ast.File{file}
}

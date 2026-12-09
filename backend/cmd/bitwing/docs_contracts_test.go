package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/docs"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// An environment variable counts as documented only on this page.
const contractsPage = "contracts"

func TestContractsPageNamesEveryEnvironmentVariableTheCodeReads(t *testing.T) {
	page, ok := docs.Find(contractsPage)
	if !ok {
		t.Fatalf("no %q page: environment variables have nowhere to be documented", contractsPage)
	}
	names, dynamic, err := envVarsRead("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, site := range dynamic {
		t.Errorf("%s reads an environment variable through a name this check cannot resolve, "+
			"so it cannot tell whether it is documented", site)
	}
	if len(names) == 0 {
		t.Fatal("found no environment variable reads at all, so this check proves nothing")
	}
	for _, name := range missingFrom(page.Body, names) {
		t.Errorf("the %q page does not name %s, which the code reads", contractsPage, name)
	}
}

// The check above cannot fail while the pages are honest, so this drives the
// walk directly: a test file's reads are scaffolding rather than the tool's own
// contract, and a directory with its own go.mod answers for its own docs.
func TestEnvVarWalkReadsNestedPackagesAndSkipsNestedModules(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("go.mod", "module fake\n\ngo 1.25\n")
	write("main.go", "package main\n\nimport \"os\"\n\nvar a = os.Getenv(\"ROOT_VAR\")\n")
	write("internal/deep/deep.go", "package deep\n\nimport \"os\"\n\nvar b, _ = os.LookupEnv(\"NESTED_VAR\")\n")
	write("internal/deep/deep_test.go", "package deep\n\nimport \"os\"\n\nvar c = os.Getenv(\"TEST_ONLY_VAR\")\n")
	write("tools/go.mod", "module fake-tools\n\ngo 1.25\n")
	write("tools/tool.go", "package tools\n\nimport \"os\"\n\nvar d = os.Getenv(\"OTHER_MODULE_VAR\")\n")

	names, dynamic, err := envVarsRead(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(dynamic) != 0 {
		t.Errorf("reported unresolved reads %v, want none", dynamic)
	}
	if got, want := strings.Join(names, ","), "NESTED_VAR,ROOT_VAR"; got != want {
		t.Fatalf("envVarsRead found %q, want %q", got, want)
	}

	const page = "bitwing reads ROOT_VAR and nothing else."
	missing := missingFrom(page, names)
	if got, want := strings.Join(missing, ","), "NESTED_VAR"; got != want {
		t.Errorf("missingFrom reported %q, want %q", got, want)
	}
}

func TestEnvVarWalkResolvesAPackageConstantAndReportsWhatItCannot(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module fake\n\ngo 1.25\n")
	write("names.go", "package main\n\nconst hookVar = \"CONST_VAR\"\n")
	write("use.go", "package main\n\nimport \"os\"\n\nvar a = os.Getenv(hookVar)\n")
	write("opaque.go", "package main\n\nimport \"os\"\n\nfunc read(k string) string { return os.Getenv(k) }\n")

	names, dynamic, err := envVarsRead(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(names, ","), "CONST_VAR"; got != want {
		t.Errorf("envVarsRead found %q, want %q", got, want)
	}
	if len(dynamic) != 1 || !strings.Contains(dynamic[0], "opaque.go") {
		t.Errorf("unresolved reads %v, want one naming opaque.go", dynamic)
	}
}

// A package-level string constant resolves to its value; anything else is
// reported rather than skipped, so an unchecked read is always visible. A
// nested module is skipped, because it answers for its own docs.
func envVarsRead(root string) (names, dynamic []string, err error) {
	seen := map[string]bool{}
	// safety: keyed per directory, because a constant is only in scope for the
	// files beside it.
	constsByDir := map[string]map[string]string{}
	type identRead struct{ dir, name, site string }
	var idents []identRead
	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			if name := d.Name(); name == ".git" || name == "testdata" {
				return fs.SkipDir
			}
			if _, statErr := os.Stat(filepath.Join(path, "go.mod")); statErr == nil {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", path, parseErr)
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		dir := filepath.Dir(path)
		for name, value := range stringConstants(file) {
			if constsByDir[dir] == nil {
				constsByDir[dir] = map[string]string{}
			}
			constsByDir[dir][name] = value
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isEnvRead(call.Fun) || len(call.Args) == 0 {
				return true
			}
			site := fmt.Sprintf("%s:%d", rel, fset.Position(call.Pos()).Line)
			switch arg := call.Args[0].(type) {
			case *ast.BasicLit:
				if arg.Kind != token.STRING {
					dynamic = append(dynamic, site)
					return true
				}
				if v, unquoteErr := strconv.Unquote(arg.Value); unquoteErr == nil {
					seen[v] = true
				}
			case *ast.Ident:
				idents = append(idents, identRead{dir: dir, name: arg.Name, site: site})
			default:
				dynamic = append(dynamic, site)
			}
			return true
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	for _, id := range idents {
		if v, ok := constsByDir[id.dir][id.name]; ok {
			seen[v] = true
			continue
		}
		dynamic = append(dynamic, id.site)
	}

	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	sort.Strings(dynamic)
	return names, dynamic, nil
}

func stringConstants(file *ast.File) map[string]string {
	out := map[string]string{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok || len(vs.Names) != len(vs.Values) {
				continue
			}
			for i, name := range vs.Names {
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				if v, err := strconv.Unquote(lit.Value); err == nil {
					out[name.Name] = v
				}
			}
		}
	}
	return out
}

func isEnvRead(fun ast.Expr) bool {
	sel, ok := fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok || pkg.Name != "os" {
		return false
	}
	return sel.Sel.Name == "Getenv" || sel.Sel.Name == "LookupEnv"
}

func missingFrom(body string, names []string) []string {
	var out []string
	for _, name := range names {
		if !strings.Contains(body, name) {
			out = append(out, name)
		}
	}
	return out
}

func TestContractsPageDocumentsLiteralDatabasePaths(t *testing.T) {
	page, ok := docs.Find(contractsPage)
	if !ok {
		t.Fatal("contracts page is missing")
	}
	for _, phrase := range []string{"A literal filesystem path", "not SQLite URI options", "Relative paths resolve from the current working directory", "Ledger access and backup operations use the same encoding"} {
		if !strings.Contains(page.Body, phrase) {
			t.Errorf("database path contract omits %q", phrase)
		}
	}
}

func TestContractsPageDocumentsEmptySnapshotRefusal(t *testing.T) {
	page, ok := docs.Find(contractsPage)
	if !ok {
		t.Fatal("contracts page is missing")
	}
	for _, phrase := range []string{"reject zero-byte snapshot files", "sidecar files", "Bitwing-specific tables are not"} {
		if !strings.Contains(page.Body, phrase) {
			t.Errorf("snapshot contract omits %q", phrase)
		}
	}
}

func TestWorkingDocsDescribeManualGroupStatuses(t *testing.T) {
	page, ok := docs.Find("working")
	if !ok {
		t.Fatal("missing working docs")
	}
	for _, status := range work.GroupStatuses {
		if !strings.Contains(page.Body, status) {
			t.Errorf("working docs omit group status %s", status)
		}
	}
	for _, contract := range []string{"group status -g G-2 -s done", "Status changes are manual", "preserve", "Completion is a separate derived indicator", "existing open groups migrate to triage", "Section choices and filters are remembered", "relative last-activity times", "last_activity_at", "dropdowns expand inline", "outline clock icon"} {
		if !strings.Contains(strings.Join(strings.Fields(page.Body), " "), contract) {
			t.Errorf("working docs omit %q", contract)
		}
	}
}

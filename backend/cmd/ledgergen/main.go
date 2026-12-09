// ledgergen derives the HTTP client, the server dispatch table and the method
// list from the Ledger interface, so the three can never disagree with it.
//
//	go run ./cmd/ledgergen -dir internal/ledger          # write
//	go run ./cmd/ledgergen -dir internal/ledger -check   # fail when stale
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	rootInterface = "Ledger"
	generatedTag  = "zz_generated_"
)

type method struct {
	Name, Req, Resp string
}

func main() {
	dir := flag.String("dir", ".", "package directory holding the Ledger interface")
	check := flag.Bool("check", false, "compare with the files on disk and exit 2 when they are stale")
	flag.Parse()

	methods, pkg, err := collect(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ledgergen:", err)
		os.Exit(1)
	}
	files := map[string][]byte{
		generatedTag + "methods.go": render(pkg, methodsTemplate, methods),
		generatedTag + "client.go":  render(pkg, clientTemplate, methods),
		generatedTag + "server.go":  render(pkg, serverTemplate, methods),
	}
	stale := false
	for name, want := range files {
		path := filepath.Join(*dir, name)
		if *check {
			have, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(have, want) {
				fmt.Fprintf(os.Stderr, "ledgergen: %s is stale; run go generate ./internal/ledger\n", path)
				stale = true
			}
			continue
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "ledgergen:", err)
			os.Exit(1)
		}
	}
	if stale {
		os.Exit(2)
	}
}

// collect parses the hand-written files, flattens Ledger's embedded
// interfaces and checks every method has the one accepted shape.
func collect(dir string) ([]method, string, error) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, "", err
	}
	var pkgName string
	interfaces := map[string]*ast.InterfaceType{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, generatedTag) {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, "", err
		}
		if pkgName != "" && f.Name.Name != pkgName {
			return nil, "", fmt.Errorf("%s holds packages %s and %s, want 1", dir, pkgName, f.Name.Name)
		}
		pkgName = f.Name.Name
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts := spec.(*ast.TypeSpec)
				if it, ok := ts.Type.(*ast.InterfaceType); ok {
					interfaces[ts.Name.Name] = it
				}
			}
		}
	}
	if pkgName == "" {
		return nil, "", fmt.Errorf("%s holds no Go files", dir)
	}
	root, ok := interfaces[rootInterface]
	if !ok {
		return nil, "", fmt.Errorf("no interface %s in %s", rootInterface, dir)
	}
	var out []method
	seen := map[string]bool{}
	var walk func(name string, it *ast.InterfaceType) error
	walk = func(name string, it *ast.InterfaceType) error {
		for _, field := range it.Methods.List {
			if len(field.Names) == 0 {
				switch t := field.Type.(type) {
				case *ast.Ident:
					embedded, ok := interfaces[t.Name]
					if !ok {
						return fmt.Errorf("%s: %s embeds %s, which is not an interface in this package", fset.Position(field.Pos()), name, t.Name)
					}
					if err := walk(t.Name, embedded); err != nil {
						return err
					}
				case *ast.SelectorExpr:
					// safety: io.Closer is lifecycle, never an operation, so an embedded
					// selector is accepted and skipped rather than rejected.
				default:
					return fmt.Errorf("%s: unsupported embedding in %s", fset.Position(field.Pos()), name)
				}
				continue
			}
			fn, ok := field.Type.(*ast.FuncType)
			if !ok {
				continue
			}
			for _, ident := range field.Names {
				m, err := shape(fset, ident.Name, fn)
				if err != nil {
					return err
				}
				if seen[m.Name] {
					return fmt.Errorf("%s: %s is declared twice", fset.Position(field.Pos()), m.Name)
				}
				seen[m.Name] = true
				out = append(out, m)
			}
		}
		return nil
	}
	if err := walk(rootInterface, root); err != nil {
		return nil, "", err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, pkgName, nil
}

// shape accepts only Name(ctx context.Context, req T) (R, error).
func shape(fset *token.FileSet, name string, fn *ast.FuncType) (method, error) {
	fail := func(why string) (method, error) {
		return method{}, fmt.Errorf("%s: %s must be %s(ctx context.Context, req %sRequest) (%sResponse, error): %s",
			fset.Position(fn.Pos()), name, name, name, name, why)
	}
	params := flatten(fn.Params)
	results := flatten(fn.Results)
	if len(params) != 2 || len(results) != 2 {
		return fail("wrong arity")
	}
	if sel, ok := params[0].(*ast.SelectorExpr); !ok || sel.Sel.Name != "Context" {
		return fail("first parameter is not context.Context")
	}
	req, ok := params[1].(*ast.Ident)
	if !ok {
		return fail("request must be a named type in this package")
	}
	resp, ok := results[0].(*ast.Ident)
	if !ok {
		return fail("response must be a named type in this package")
	}
	if e, ok := results[1].(*ast.Ident); !ok || e.Name != "error" {
		return fail("second result is not error")
	}
	if req.Name != name+"Request" || resp.Name != name+"Response" {
		return fail("request and response are named after the method")
	}
	return method{Name: name, Req: req.Name, Resp: resp.Name}, nil
}

func flatten(list *ast.FieldList) []ast.Expr {
	if list == nil {
		return nil
	}
	var out []ast.Expr
	for _, f := range list.List {
		n := len(f.Names)
		if n == 0 {
			n = 1
		}
		for i := 0; i < n; i++ {
			out = append(out, f.Type)
		}
	}
	return out
}

func render(pkg string, body func(*bytes.Buffer, []method), methods []method) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "// Code generated by ledgergen. DO NOT EDIT.\npackage %s\n\n", pkg)
	body(&b, methods)
	src, err := format.Source(b.Bytes())
	if err != nil {
		fmt.Fprintln(os.Stderr, "ledgergen: generated code does not format:", err)
		fmt.Fprintln(os.Stderr, b.String())
		os.Exit(1)
	}
	return src
}

func methodsTemplate(b *bytes.Buffer, methods []method) {
	b.WriteString("// Methods lists every operation on Ledger, sorted, as the wire names them.\nvar Methods = []string{\n")
	for _, m := range methods {
		fmt.Fprintf(b, "\t%q,\n", m.Name)
	}
	b.WriteString("}\n")
}

func clientTemplate(b *bytes.Buffer, methods []method) {
	if len(methods) > 0 {
		b.WriteString("import \"context\"\n\n")
	}
	b.WriteString("var _ Ledger = (*Client)(nil)\n\n")
	for _, m := range methods {
		fmt.Fprintf(b, "func (c *Client) %s(ctx context.Context, req %s) (%s, error) {\n\treturn call[%s, %s](ctx, c, %q, req)\n}\n\n",
			m.Name, m.Req, m.Resp, m.Req, m.Resp, m.Name)
	}
}

func serverTemplate(b *bytes.Buffer, methods []method) {
	b.WriteString("import (\n\t\"context\"\n\t\"net/http\"\n)\n\n")
	b.WriteString("// operations maps each wire name to the handler that serves it.\nvar operations = map[string]func(Ledger) http.HandlerFunc{\n")
	for _, m := range methods {
		fmt.Fprintf(b, "\t%q: func(l Ledger) http.HandlerFunc {\n\t\treturn serve(l, func(l Ledger, ctx context.Context, req %s) (%s, error) { return l.%s(ctx, req) })\n\t},\n",
			m.Name, m.Req, m.Resp, m.Name)
	}
	b.WriteString("}\n")
	if len(methods) == 0 {
		b.WriteString("\nvar _ = context.Background\n")
	}
}

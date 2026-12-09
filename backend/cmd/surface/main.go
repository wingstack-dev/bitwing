// surface writes a deterministic snapshot of bitwing's covered configuration shapes to
// <out-dir>; bin/check-surface.sh diffs it against the checked-in .apisnapshot/ tree.
//
//	go run ./cmd/surface <out-dir>
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: surface <out-dir>")
		os.Exit(2)
	}
	outDir := os.Args[1]
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		die("mkdir %s: %v", outDir, err)
	}

	writeFile(outDir, "config.txt",
		snapshotStruct("bitwingconfig.Config shape (~/.bitwing/config.yaml)", reflect.TypeOf(bitwingconfig.Config{})))
}

func writeFile(dir, name, body string) {
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		die("write %s: %v", name, err)
	}
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "surface: "+format+"\n", args...)
	os.Exit(1)
}

// snapshotStruct emits one "field.path: gotype" line per leaf field, sorted; struct slices recurse under "[]".
func snapshotStruct(header string, t reflect.Type) string {
	var lines []string
	walkStruct(t, "", &lines)
	sort.Strings(lines)
	var b bytes.Buffer
	fmt.Fprintf(&b, "# %s (path: gotype)\n\n", header)
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}

func walkStruct(t reflect.Type, prefix string, lines *[]string) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := fieldName(f)
		if name == "-" {
			continue
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		emitField(f.Type, path, lines)
	}
}

// fieldName uses only a tag's first comma-separated token: "source_dir,omitempty" -> "source_dir".
func fieldName(f reflect.StructField) string {
	for _, key := range []string{"json", "yaml"} {
		if tag := f.Tag.Get(key); tag != "" {
			name := strings.Split(tag, ",")[0]
			if name != "" {
				return name
			}
		}
	}
	return f.Name
}

func emitField(ft reflect.Type, path string, lines *[]string) {
	switch ft.Kind() {
	case reflect.Pointer:
		emitField(ft.Elem(), path, lines)
	case reflect.Struct:
		walkStruct(ft, path, lines)
	case reflect.Slice, reflect.Array:
		if ft.Elem().Kind() == reflect.Struct {
			walkStruct(ft.Elem(), path+"[]", lines)
			return
		}
		*lines = append(*lines, path+": "+ft.String())
	case reflect.Map:
		elem := ft.Elem()
		if elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		if elem.Kind() == reflect.Struct {
			walkStruct(elem, path+".<name>", lines)
			return
		}
		*lines = append(*lines, path+": "+ft.String())
	default:
		*lines = append(*lines, path+": "+ft.String())
	}
}

package jobs

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

func TestReadmeJustifiesEveryDirectGoDependency(t *testing.T) {
	root := filepath.Join("..", "..")
	data, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(data), "## Dependencies\n")
	if !ok {
		t.Fatal("README has no Dependencies section")
	}
	section, _, _ = strings.Cut(section, "\n### ")
	expected := map[string]bool{}
	for _, name := range []string{"backend", ".sparkwing"} {
		filename := filepath.Join(root, name, "go.mod")
		data, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		module, err := modfile.Parse(filename, data, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, required := range module.Require {
			if !required.Indirect {
				expected[required.Mod.Path] = true
			}
		}
	}
	var documented []string
	for _, match := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(section, -1) {
		first, _, hasSlash := strings.Cut(match[1], "/")
		if hasSlash && strings.Contains(first, ".") {
			documented = append(documented, match[1])
		}
	}
	slices.Sort(documented)
	var required []string
	for name := range expected {
		required = append(required, name)
	}
	slices.Sort(required)
	if !slices.Equal(documented, required) {
		t.Errorf("README dependencies = %v, direct requires = %v", documented, required)
	}
}

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

func completionFixture() *cli.Command {
	root := &cli.Command{Use: "bitwing"}
	root.PersistentFlags().String("remote", "", "Remote endpoint")
	group := &cli.Command{Use: "ticket", Aliases: []string{"t"}}
	leaf := &cli.Command{Use: "show", Aliases: []string{"s"}}
	leaf.Flags().StringP("id", "i", "", "Ticket ID")
	leaf.Flags().Bool("secret", false, "")
	_ = leaf.Flags().MarkHidden("secret")
	group.AddCommand(leaf)
	root.AddCommand(group, &cli.Command{Use: "private", Hidden: true})
	return root
}

func TestCompletionMetadata(t *testing.T) {
	root := completionFixture()
	pages := completionPages(root)
	if len(pages) != 3 {
		t.Fatalf("pages: %+v", pages)
	}
	if got := pages[0].transitions["t"]; got != "ticket" {
		t.Fatalf("alias path = %q", got)
	}
	if got := pages[1].transitions["s"]; got != "ticket show" {
		t.Fatalf("nested alias path = %q", got)
	}
	for _, page := range pages {
		if !strings.Contains(strings.Join(page.words, " "), "--remote") {
			t.Errorf("%q lacks inherited remote flag", page.path)
		}
	}
	words := strings.Join(pages[2].words, " ")
	for _, want := range []string{"--id", "-i", "--help", "-h"} {
		if !strings.Contains(words, want) {
			t.Errorf("missing %s: %s", want, words)
		}
	}
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			var out bytes.Buffer
			if err := writeCompletion(&out, shell, root); err != nil {
				t.Fatal(err)
			}
			for _, forbidden := range []string{"private", "--secret"} {
				if strings.Contains(out.String(), forbidden) {
					t.Errorf("hidden completion %q", forbidden)
				}
			}
			if !strings.Contains(out.String(), "ticket show") {
				t.Fatal("nested command missing")
			}
		})
	}
}

func TestCompletionBashExecution(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}
	var script bytes.Buffer
	if err := writeCompletion(&script, "bash", completionFixture()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, words, index, want, absent string }{
		{"root", "bitwing ''", "1", "ticket", "private"},
		{"nested alias", "bitwing t ''", "2", "show", "ticket"},
		{"leaf alias", "bitwing t s --i", "3", "--id", "show"},
		{"global value", "bitwing --remote ticket t ''", "4", "show", "ticket"},
		{"pending value", "bitwing ticket show --id ''", "4", "", "--id"},
		{"terminator", "bitwing ticket show -- ''", "4", "", "--id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := script.String() + "\nCOMP_WORDS=(" + tc.words + "); COMP_CWORD=" + tc.index + "; COMPREPLY=(); _bitwing; printf '%s\\n' \"${COMPREPLY[@]}\"\n"
			out, err := exec.Command(bash, "-c", source).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got := strings.Fields(string(out))
			contains := func(s string) bool {
				for _, word := range got {
					if word == s {
						return true
					}
				}
				return false
			}
			if tc.want != "" && !contains(tc.want) {
				t.Errorf("want %q in %q", tc.want, out)
			}
			if contains(tc.absent) {
				t.Errorf("unexpected %q in %q", tc.absent, out)
			}
		})
	}
}

func TestCompletionShellSyntax(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			binary := shell
			if shell == "powershell" {
				binary = "pwsh"
			}
			path, err := exec.LookPath(binary)
			if err != nil {
				t.Skip(binary + " unavailable")
			}
			var out bytes.Buffer
			if err := writeCompletion(&out, shell, completionFixture()); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(t.TempDir(), "completion")
			if err := os.WriteFile(file, out.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{"-n", file}
			if shell == "powershell" {
				args = []string{"-NoProfile", "-NonInteractive", "-Command", "$tokens=$null; $errors=$null; [System.Management.Automation.Language.Parser]::ParseFile('" + strings.ReplaceAll(file, "'", "''") + "',[ref]$tokens,[ref]$errors) > $null; if ($errors.Count) { $errors; exit 1 }"}
			}
			if result, err := exec.Command(path, args...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, result)
			}
		})
	}
}

func TestCompletionLiveTree(t *testing.T) {
	pages := completionPages(newRootCmd())
	found := map[string]bool{}
	for _, page := range pages {
		found[page.path] = true
	}
	for _, path := range []string{"ticket", "ticket show"} {
		if !found[path] {
			t.Errorf("live command missing: %s", path)
		}
	}
	if found["completion"] {
		t.Error("hidden completion group leaked")
	}
	cmd := completionCmd()
	if !cmd.Hidden {
		t.Error("completion group must stay hidden")
	}
	shells := map[string]bool{}
	for _, child := range cmd.Commands() {
		shells[child.Name()] = true
	}
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		if !shells[shell] {
			t.Errorf("missing shell %s", shell)
		}
	}
}

func TestCompletionCommandWritesRawScript(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			cmd := completionCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{shell, "--no-descriptions", "-o", "plain"})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if out.Len() == 0 || strings.HasPrefix(out.String(), "{") {
				t.Fatalf("expected raw shell script, got %q", out.String())
			}
		})
	}
}

func TestCompletionZshExecution(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh unavailable")
	}
	var script bytes.Buffer
	if err := writeCompletion(&script, "zsh", completionFixture()); err != nil {
		t.Fatal(err)
	}
	source := "compdef() { :; }\ncompadd() { shift; printf '%s\\n' \"$@\"; }\n" + script.String() + "\nwords=(bitwing --remote ticket t s ''); CURRENT=6; _bitwing\n"
	out, err := exec.Command(zsh, "-f", "-c", source).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "--id\n") {
		t.Fatalf("nested alias lacks flags: %s", out)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"

	"gopkg.in/yaml.v3"
)

func TestOutputEveryLeafHelpAndValidation(t *testing.T) {
	raw, err := os.ReadFile("testdata/output-surfaces.json")
	if err != nil {
		t.Fatal(err)
	}
	var classes map[string]string
	if err := json.Unmarshal(raw, &classes); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	seen := map[string]string{}
	var walk func(*cli.Command)
	walk = func(cmd *cli.Command) {
		children := cmd.Commands()
		if len(children) > 0 {
			for _, child := range children {
				walk(child)
			}
			return
		}
		path := strings.TrimPrefix(cmd.CommandPath(), "bitwing ")
		kind := classes[path]
		switch kind {
		case "record", "list", "artifact", "data-or-document", "stream", "foreground":
		default:
			t.Errorf("classify new leaf %s", path)
		}
		seen[path] = kind
		t.Run(path, func(t *testing.T) {
			args := strings.Fields(path)
			result := nativeCLI(t, home, false, append(args, "--help")...)
			if result.Status != 0 {
				t.Fatal(result)
			}
			if assertNDJSON(t, path, result.Stdout) != 1 {
				t.Fatal(result)
			}
			var help struct{ Kind, Text string }
			if err := json.Unmarshal([]byte(result.Stdout), &help); err != nil {
				t.Fatal(err)
			}
			if help.Kind != "help" || !strings.Contains(help.Text, "Usage:") || !strings.Contains(help.Text, "--output") {
				t.Fatal(help)
			}
			for _, flags := range [][]string{{"--output="}, {"-o", "wrong"}, {"--output"}} {
				result := nativeCLI(t, home, false, append(append([]string{}, args...), flags...)...)
				if result.Status == 0 || result.Stdout != "" || !strings.Contains(result.Stderr, "output") {
					t.Fatalf("%v: %+v", flags, result)
				}
			}
		})
	}
	walk(newRootCmd())
	if !reflect.DeepEqual(seen, classes) {
		t.Fatalf("classification differs from live leaves: got %v want %v", seen, classes)
	}
	if _, err := os.Stat(filepath.Join(home, ".bitwing")); !os.IsNotExist(err) {
		t.Fatalf("help/invalid output changed state: %v", err)
	}
}

func TestOutputTextModesThroughPipeAndPTY(t *testing.T) {
	home := t.TempDir()
	for _, args := range [][]string{{"--help"}, {"help", "ticket"}, {"info", "--for-agent"}, {"docs", "contracts"}, {"completion", "bash"}, {"ticket", "export"}} {
		for _, terminal := range []bool{false, true} {
			for _, mode := range []string{"", "json", "pretty", "plain"} {
				argv := append([]string{}, args...)
				if mode != "" {
					argv = append(argv, "--output="+mode)
				}
				result := nativeCLI(t, home, terminal, argv...)
				if result.Status != 0 {
					t.Fatalf("%v tty=%v: %+v", argv, terminal, result)
				}
				isJSON := mode == "json" || (mode == "" && !terminal)
				if isJSON {
					if assertNDJSON(t, strings.Join(argv, " "), result.Stdout) != 1 {
						t.Fatal(result)
					}
					var record map[string]any
					if err := json.Unmarshal([]byte(result.Stdout), &record); err != nil {
						t.Fatal(err)
					}
					if strings.Contains(record["text"].(string), "\x1b[") {
						t.Fatal(record)
					}
					if record["kind"] == "" || record["text"] == "" {
						t.Fatal(record)
					}
				} else if result.Stdout == "" || json.Valid([]byte(result.Stdout)) {
					t.Fatalf("expected text: %+v", result)
				}
			}
		}
	}
}

func TestOutputLedgerZeroOneManyAndCompactMutation(t *testing.T) {
	home := t.TempDir()
	result := nativeCLI(t, home, false, "ticket", "list")
	if result.Status != 0 || result.Stdout != "" {
		t.Fatal(result)
	}
	for i := 0; i < 3; i++ {
		result = nativeCLI(t, home, false, "ticket", "create", "-t", "output fixture", "--body", "## Summary\nprivate detail\n## What\nsecond line\n## Why\nfixture")
		if result.Status != 0 || assertNDJSON(t, "create", result.Stdout) != 1 {
			t.Fatal(result)
		}
		result = nativeCLI(t, home, false, "ticket", "list")
		rows := decodeNDJSON[map[string]any](t, result.Stdout)
		if result.Status != 0 || len(rows) != i+1 || strings.Contains(result.Stdout, "private detail") {
			t.Fatal(result)
		}
		for _, line := range strings.Split(strings.TrimSuffix(result.Stdout, "\n"), "\n") {
			if !json.Valid([]byte(line)) {
				t.Fatalf("head cut lost record: %q", line)
			}
		}
	}
	for _, args := range [][]string{{"ticket", "show", "-i", "BW-1"}, {"backup", "run", "--no-upload"}, {"init"}, {"config", "set", "--backup-keep-count", "3"}, {"config", "show"}, {"profile", "list"}, {"tools", "surface"}} {
		result := nativeCLI(t, home, false, args...)
		if result.Status != 0 || assertNDJSON(t, strings.Join(args, " "), result.Stdout) < 1 {
			t.Fatalf("%v: %+v", args, result)
		}
	}
}

func TestOutputArtifactConsumers(t *testing.T) {
	home := t.TempDir()
	completion := nativeCLI(t, home, false, "completion", "bash", "-o=plain")
	if completion.Status != 0 {
		t.Fatal(completion)
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(completion.Stdout)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("source artifact: %v: %s", err, out)
	}
	result := nativeCLI(t, home, false, "ticket", "create", "-t", "exported")
	if result.Status != 0 {
		t.Fatal(result)
	}
	export := nativeCLI(t, home, false, "ticket", "export", "--format=yaml", "--output=plain")
	if export.Status != 0 {
		t.Fatal(export)
	}
	var tickets []exportTicket
	if err := yaml.Unmarshal([]byte(export.Stdout), &tickets); err != nil || len(tickets) != 1 || tickets[0].Title != "exported" {
		t.Fatalf("YAML consumer: %v %+v", err, tickets)
	}
	jsonExport := nativeCLI(t, home, false, "ticket", "export", "--format=yaml")
	var document struct{ Kind, Text string }
	if err := json.Unmarshal([]byte(jsonExport.Stdout), &document); err != nil || document.Text != export.Stdout {
		t.Fatalf("artifact bytes differ: %v %+v", err, document)
	}
}

func TestOutputUtilitiesAndFailures(t *testing.T) {
	home := t.TempDir()
	gitForTest(t, home, "init", "-q", "-b", "main")
	writeFileAt(t, filepath.Join(home, "file.txt"), "TARGET\n")
	gitForTest(t, home, "add", "file.txt")
	gitForTest(t, home, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture message")
	for _, args := range [][]string{
		{"tools", "git", "branches"},
		{"tools", "git", "search-messages", "-q", "fixture"},
		{"tools", "git", "search-diffs", "-q", "TARGET"},
		{"tools", "git", "search-history", "-f", "file.txt"},
		{"tools", "git", "search-blame", "-f", "file.txt"},
		{"tools", "git", "search-show", "-f", "file.txt"},
		{"tools", "riplace", "-s", "TARGET", "-r", "replaced", "--dry-run"},
	} {
		for _, terminal := range []bool{false, true} {
			result := nativeCLI(t, home, terminal, args...)
			if result.Status != 0 {
				t.Fatalf("%v: %+v", args, result)
			}
			if !terminal {
				assertNDJSON(t, strings.Join(args, " "), result.Stdout)
			}
			if !terminal && strings.Contains(result.Stdout, "\x1b[") {
				t.Fatal(result)
			}
		}
	}
	for _, args := range [][]string{{"group", "list"}, {"tools", "git", "search-show", "-f", "absent"}, {"serve", "run", "--no-ui", "-o", "json"}} {
		result := nativeCLI(t, home, false, args...)
		if result.Status == 0 || result.Stdout != "" || result.Stderr == "" {
			t.Fatalf("%v: %+v", args, result)
		}
	}
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, fixture := range []struct {
		script        string
		status, count int
	}{
		{"#!/bin/sh\nexit 1\n", 0, 0},
		{"#!/bin/sh\nprintf 'COMMAND PID USER FD TYPE DEVICE SIZE/OFF NODE NAME\\nnode 123 fixture 1u IPv4 0 0t0 TCP 127.0.0.1:3201 (LISTEN)\\n'\n", 0, 1},
		{"#!/bin/sh\necho denied >&2\nexit 2\n", 1, 0},
	} {
		if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte(fixture.script), 0o700); err != nil {
			t.Fatal(err)
		}
		result := nativeCLI(t, home, false, "tools", "ports", "list")
		if result.Status != fixture.status || assertNDJSON(t, "ports list", result.Stdout) != fixture.count {
			t.Fatal(result)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "lsof"), []byte("#!/bin/sh\necho 123\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "kill"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	result := nativeCLI(t, home, false, "tools", "ports", "kill", "-p", "3201")
	if result.Status != 1 || result.Stdout != "" {
		t.Fatal(result)
	}
	result = nativeCLI(t, home, false, "tools", "riplace", "-s", "TARGET", "-r", "changed", "--output=")
	content, err := os.ReadFile(filepath.Join(home, "file.txt"))
	if err != nil || result.Status != 1 || !bytes.Equal(content, []byte("TARGET\n")) {
		t.Fatalf("invalid mode mutated fixture: %+v, %v", result, err)
	}
}

func TestOutputListsOmitSelectedContent(t *testing.T) {
	useTempWorkDB(t)
	mustRunCLI(t, findingCmd(), "add", "-m", "selection title\nprivate finding detail", "-k", "drift", "-o", "plain")
	listed := mustRunCLI(t, findingCmd(), "list", "-o", "json")
	if strings.Contains(listed, "private finding detail") || !strings.Contains(listed, "selection title") {
		t.Fatal(listed)
	}
	shown := mustRunCLI(t, findingCmd(), "show", "--id", "1", "-o", "json")
	if !strings.Contains(shown, "private finding detail") {
		t.Fatal(shown)
	}
	mustRunCLI(t, choreCmd(), "add", "--name", "selection", "--executor", "fixture", "--every", "1d", "--message", "private chore prompt", "-o", "plain")
	listed = mustRunCLI(t, choreCmd(), "list", "-o", "json")
	if strings.Contains(listed, "private chore prompt") || strings.Contains(listed, `"contract"`) {
		t.Fatal(listed)
	}
	shown = mustRunCLI(t, choreCmd(), "show", "--name", "selection", "-o", "json")
	if !strings.Contains(shown, "private chore prompt") {
		t.Fatal(shown)
	}
	mustRunCLI(t, activityCmd(), "add", "-m", "selection line\nprivate activity detail", "-o", "plain")
	listed = mustRunCLI(t, activityCmd(), "list", "-o", "json")
	if strings.Contains(listed, "private activity detail") || strings.Contains(listed, `"activity"`) {
		t.Fatal(listed)
	}
	shown = mustRunCLI(t, activityCmd(), "show", "-i", "A-1", "-o", "json")
	if !strings.Contains(shown, "private activity detail") {
		t.Fatal(shown)
	}
}

func TestOutputTreeAndExtensionListsOmitBodies(t *testing.T) {
	useTempWorkDB(t)
	body := "## Summary\nprivate nested body\n## What\nfixture\n## Why\nfixture"
	mustRunCLI(t, ticketCmd(), "create", "-t", "tree ticket", "-b", body, "-o", "plain")
	mustRunCLI(t, groupCmd(), "create", "-t", "tree group", "-d", "private group description", "-o", "plain")
	mustRunCLI(t, groupCmd(), "add", "-g", "G-1", "-t", "BW-1", "-o", "plain")
	index := mustRunCLI(t, groupCmd(), "tree", "-o", "json")
	if strings.Contains(index, "private nested body") || strings.Contains(index, "private group description") || !strings.Contains(index, "tree ticket") {
		t.Fatal(index)
	}
	detail := mustRunCLI(t, groupCmd(), "show", "-g", "G-1", "-o", "json")
	if !strings.Contains(detail, "private group description") {
		t.Fatal(detail)
	}
	mustRunCLI(t, ticketCmd(), "ext", "set", "-i", "BW-1", "--ns", "fixture", "--data", `{"private":"extension body"}`, "-o", "plain")
	index = mustRunCLI(t, ticketCmd(), "ext", "list", "-i", "BW-1", "-o", "json")
	if strings.Contains(index, "extension body") || !strings.Contains(index, `"namespace":"fixture"`) {
		t.Fatal(index)
	}
	detail = mustRunCLI(t, ticketCmd(), "ext", "get", "-i", "BW-1", "--ns", "fixture", "-o", "json")
	if !strings.Contains(detail, "extension body") {
		t.Fatal(detail)
	}
}

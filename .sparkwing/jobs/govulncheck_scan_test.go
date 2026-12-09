package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

func TestLocalGovulncheckCommandUsesOfflineMirror(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "db")
	if err := os.MkdirAll(filepath.Join(db, "index"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(db, "index", "db.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(root, "govulncheck")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho 'Scanner: govulncheck@v1.4.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("BITWING_VULNDB", db)

	command, err := localGovulncheckCommand()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GOPROXY=off", "GOSUMDB=off", tool, "file://", "-scan package"} {
		if !strings.Contains(command, want) {
			t.Errorf("command %q does not contain %q", command, want)
		}
	}
	for _, unwanted := range []string{"https://", "go run"} {
		if strings.Contains(command, unwanted) {
			t.Errorf("command %q contains %q", command, unwanted)
		}
	}
}

func TestLocalGovulncheckCommandFindsGOBINOutsidePath(t *testing.T) {
	root := t.TempDir()
	pathBin := filepath.Join(root, "path-bin")
	goBin := filepath.Join(root, "go-bin")
	db := filepath.Join(root, "db")
	if err := os.MkdirAll(filepath.Join(db, "index"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pathBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(goBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(db, "index", "db.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(goBin, "govulncheck")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho 'Scanner: govulncheck@v1.4.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	goTool := filepath.Join(pathBin, "go")
	if err := os.WriteFile(goTool, []byte("#!/bin/sh\ntest \"$1\" = env && test \"$2\" = GOBIN && printf '%s\\n' \"$GOBIN\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", pathBin)
	t.Setenv("GOBIN", goBin)
	t.Setenv("BITWING_VULNDB", db)

	command, err := localGovulncheckCommand()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, tool) {
		t.Fatalf("command %q does not use scanner at %q", command, tool)
	}
}

func TestLocalGovulncheckCommandFailsClosedWithoutMirror(t *testing.T) {
	root := t.TempDir()
	tool := filepath.Join(root, "govulncheck")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho 'Scanner: govulncheck@v1.4.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("BITWING_VULNDB", filepath.Join(root, "missing"))

	_, err := localGovulncheckCommand()
	if err == nil || !strings.Contains(err.Error(), "local Go vulnerability database is unavailable") {
		t.Fatalf("localGovulncheckCommand() error = %v", err)
	}
}

func TestLocalGovulncheckCommandRejectsScannerDrift(t *testing.T) {
	root := t.TempDir()
	tool := filepath.Join(root, "govulncheck")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\necho 'Scanner: govulncheck@v9.0.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	t.Setenv("BITWING_VULNDB", filepath.Join(root, "unused"))

	_, err := localGovulncheckCommand()
	if err == nil || !strings.Contains(err.Error(), "must be v1.4.0") {
		t.Fatalf("localGovulncheckCommand() error = %v", err)
	}
}

func TestModulePackagePreflightUsesOfflineGoResolution(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())
	root := t.TempDir()
	tool := filepath.Join(root, "go")
	script := "#!/bin/sh\n" +
		"test \"$GOPROXY\" = off && test \"$GOSUMDB\" = off || exit 9\n" +
		"echo 'matched no packages'\n"
	if err := os.WriteFile(tool, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))

	empty, err := moduleHasNoPackagesWithEnv(commandCtx, ".", map[string]string{
		"GOPROXY": "off",
		"GOSUMDB": "off",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !empty {
		t.Fatal("package preflight did not use the offline environment")
	}
}

func TestClassifyGovulncheckStdlibImportedIsDowngraded(t *testing.T) {
	stream := findingMsg("GO-2026-5856", frame("stdlib", "crypto/tls")) +
		findingMsg("GO-2026-5856", frame("stdlib", ""))
	class, err := classifyGovulncheck(stream)
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if got := strings.Join(class.stdlib, ","); got != "GO-2026-5856" {
		t.Fatalf("stdlib = %q, want GO-2026-5856", got)
	}
	if len(class.blocking) != 0 {
		t.Fatalf("blocking = %v, want none", class.blocking)
	}
}

func TestClassifyGovulncheckDependencyImportedBlocks(t *testing.T) {
	stream := findingMsg("GO-2026-1234", frame("example.com/dep", "example.com/dep/pkg"))
	class, err := classifyGovulncheck(stream)
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if got := strings.Join(class.blocking, ","); got != "GO-2026-1234" {
		t.Fatalf("blocking = %q, want GO-2026-1234", got)
	}
	if len(class.stdlib) != 0 {
		t.Fatalf("stdlib = %v, want none", class.stdlib)
	}
}

// Module-only means Trace[0] carries no package. Ignoring it mirrors
// govulncheck's own package-level exit criterion.
func TestClassifyGovulncheckModuleOnlyIsIgnored(t *testing.T) {
	stream := findingMsg("GO-2026-5005", frame("golang.org/x/crypto", ""))
	class, err := classifyGovulncheck(stream)
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if len(class.blocking) != 0 || len(class.stdlib) != 0 {
		t.Fatalf("module-only finding classified: blocking=%v stdlib=%v", class.blocking, class.stdlib)
	}
}

// A stdlib CVE must never mask a real dependency vuln.
func TestClassifyGovulncheckMixedBlocksAndDowngrades(t *testing.T) {
	stream := findingMsg("GO-2026-5856", frame("stdlib", "net/http")) +
		findingMsg("GO-2026-1234", frame("example.com/dep", "example.com/dep/pkg")) +
		findingMsg("GO-2026-5005", frame("golang.org/x/crypto", ""))
	class, err := classifyGovulncheck(stream)
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if got := strings.Join(class.blocking, ","); got != "GO-2026-1234" {
		t.Fatalf("blocking = %q, want GO-2026-1234", got)
	}
	if got := strings.Join(class.stdlib, ","); got != "GO-2026-5856" {
		t.Fatalf("stdlib = %q, want GO-2026-5856", got)
	}
}

func TestClassifyGovulncheckDedupesOSV(t *testing.T) {
	stream := findingMsg("GO-2026-5856", frame("stdlib", "")) +
		findingMsg("GO-2026-5856", frame("stdlib", "crypto/tls")) +
		findingMsg("GO-2026-5856", frame("stdlib", "crypto/tls"))
	class, err := classifyGovulncheck(stream)
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if len(class.stdlib) != 1 {
		t.Fatalf("stdlib = %v, want one entry", class.stdlib)
	}
}

func TestClassifyGovulncheckNoFindings(t *testing.T) {
	stream := `{"config":{"scan_level":"package"}}` + "\n" +
		`{"progress":{"message":"scanning"}}` + "\n"
	class, err := classifyGovulncheck(stream)
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if len(class.blocking) != 0 || len(class.stdlib) != 0 {
		t.Fatalf("expected no findings, got blocking=%v stdlib=%v", class.blocking, class.stdlib)
	}
	if empty, err := classifyGovulncheck(""); err != nil || len(empty.blocking) != 0 || len(empty.stdlib) != 0 {
		t.Fatalf("empty stream: %+v err=%v", empty, err)
	}
}

func TestClassifyGovulncheckMalformedErrors(t *testing.T) {
	if _, err := classifyGovulncheck(`{"finding": {`); err == nil {
		t.Fatal("expected an error on malformed JSON")
	}
}

func frame(module, pkg string) string {
	if pkg == "" {
		return `{"module":"` + module + `"}`
	}
	return `{"module":"` + module + `","package":"` + pkg + `"}`
}

func findingMsg(osv, topFrame string) string {
	return `{"finding":{"osv":"` + osv + `","trace":[` + topFrame + `]}}` + "\n"
}

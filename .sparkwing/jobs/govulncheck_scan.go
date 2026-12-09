package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

// stdlibModule is the module path govulncheck assigns to importable
// standard-library packages.
const stdlibModule = "stdlib"

const govulncheckVersion = "v1.4.0"

// govulncheckAllModules scans every committed module and blocks the push on
// imported vulnerabilities, except stdlib findings, which are downgraded to
// warnings because they are fixable only by a Go toolchain upgrade.
//
// The scan runs in package mode because symbol-level source analysis panicked
// on generic types under go1.26.4 ("ForEachElement called on type containing
// *types.TypeParam"), failing pushes at random. In -json mode govulncheck
// always exits 0, so the gate classifies findings itself.
func govulncheckAllModules(ctx context.Context) error {
	command, err := localGovulncheckCommand()
	if err != nil {
		return err
	}
	dirs, err := allModuleDirs(ctx)
	if err != nil {
		return err
	}
	var blocking, warnings []string
	offline := map[string]string{"GOPROXY": "off", "GOSUMDB": "off"}
	for _, dir := range dirs {
		rel, _ := filepath.Rel(sparkwing.WorkDir(), dir)
		if rel == "" {
			rel = "."
		}
		if empty, err := moduleHasNoPackagesWithEnv(ctx, rel, offline); err == nil && empty {
			continue
		}
		out, err := sparkwing.Bash(ctx, fmt.Sprintf(`cd %q && %s`, rel, command)).String()
		if err != nil {
			// safety: -json mode exits 0 even when vulnerabilities are found, so
			// a non-zero exit is a real tooling failure. Fail closed.
			blocking = append(blocking, fmt.Sprintf("%s: govulncheck failed to run: %v", rel, err))
			continue
		}
		class, perr := classifyGovulncheck(out)
		if perr != nil {
			blocking = append(blocking, fmt.Sprintf("%s: cannot parse govulncheck output: %v", rel, perr))
			continue
		}
		for _, osv := range class.blocking {
			blocking = append(blocking, fmt.Sprintf("%s: %s", rel, osv))
		}
		for _, osv := range class.stdlib {
			warnings = append(warnings, fmt.Sprintf("%s: %s", rel, osv))
		}
	}
	for _, w := range warnings {
		sparkwing.Info(ctx, "govulncheck: imported stdlib vulnerability %s is fixable only by a Go toolchain upgrade; downgraded to a warning (not blocking the push)", w)
	}
	if len(blocking) > 0 {
		return fmt.Errorf(
			"govulncheck found %d imported vulnerability finding(s) (stdlib-only findings are downgraded to warnings):\n  - %s",
			len(blocking), strings.Join(blocking, "\n  - "),
		)
	}
	return nil
}

func localGovulncheckCommand() (string, error) {
	tool, err := localGovulncheckPath()
	if err != nil {
		return "", fmt.Errorf("govulncheck is not installed; run bash bin/sync-vulndb.sh: %w", err)
	}
	version, err := exec.Command(tool, "-version").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("read govulncheck version: %w", err)
	}
	if want := "Scanner: govulncheck@" + govulncheckVersion; !strings.Contains(string(version), want) {
		return "", fmt.Errorf("govulncheck must be %s; run bash bin/sync-vulndb.sh", govulncheckVersion)
	}
	dir := os.Getenv("BITWING_VULNDB")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("locate the local vulnerability database: %w", err)
		}
		dir = filepath.Join(home, ".cache", "bitwing", "vulndb")
	}
	if _, err := os.Stat(filepath.Join(dir, "index", "db.json")); err != nil {
		return "", fmt.Errorf("local Go vulnerability database is unavailable at %s; run bash bin/sync-vulndb.sh: %w", dir, err)
	}
	db := (&url.URL{Scheme: "file", Path: dir}).String()
	return fmt.Sprintf("GOPROXY=off GOSUMDB=off %q -db %q -scan package -json ./...", tool, db), nil
}

// localGovulncheckPath follows Go's install-location contract for a
// non-interactive caller that did not inherit GOBIN in PATH; sync-vulndb.sh
// installs the pinned scanner there.
func localGovulncheckPath() (string, error) {
	if tool, err := exec.LookPath("govulncheck"); err == nil {
		return tool, nil
	}
	goBin, err := exec.Command("go", "env", "GOBIN").Output()
	if err != nil {
		return "", fmt.Errorf("resolve GOBIN: %w", err)
	}
	dir := strings.TrimSpace(string(goBin))
	if dir == "" {
		goPath, pathErr := exec.Command("go", "env", "GOPATH").Output()
		if pathErr != nil {
			return "", fmt.Errorf("resolve GOPATH: %w", pathErr)
		}
		paths := filepath.SplitList(strings.TrimSpace(string(goPath)))
		if len(paths) == 0 || paths[0] == "" {
			return "", fmt.Errorf("go install directory is empty")
		}
		dir = filepath.Join(paths[0], "bin")
	}
	tool := filepath.Join(dir, "govulncheck")
	info, err := os.Stat(tool)
	if err != nil {
		return "", err
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("%s is not executable", tool)
	}
	return tool, nil
}

type govulnClassification struct {
	blocking []string
	stdlib   []string
}

// These mirror the subset of govulncheck's JSON stream the gate reads. See
// golang.org/x/vuln/internal/govulncheck.
type govulnMessage struct {
	Finding *govulnFinding `json:"finding"`
}

type govulnFinding struct {
	OSV   string        `json:"osv"`
	Trace []govulnFrame `json:"trace"`
}

type govulnFrame struct {
	Module  string `json:"module"`
	Package string `json:"package"`
}

// classifyGovulncheck reports which OSVs a package-level -json stream marks as
// imported, split into stdlib and non-stdlib, each reported once. It mirrors
// govulncheck's own criterion: imported means the most specific trace frame
// (Trace[0]) names a package, so module-only findings are ignored.
func classifyGovulncheck(jsonStream string) (govulnClassification, error) {
	var res govulnClassification
	blockingSeen := map[string]bool{}
	stdlibSeen := map[string]bool{}
	dec := json.NewDecoder(strings.NewReader(jsonStream))
	for {
		var m govulnMessage
		if err := dec.Decode(&m); err != nil {
			if err == io.EOF {
				break
			}
			return govulnClassification{}, err
		}
		f := m.Finding
		if f == nil || len(f.Trace) == 0 {
			continue
		}
		top := f.Trace[0]
		if top.Package == "" {
			continue // safety: module-only finding: required but not imported
		}
		if top.Module == stdlibModule {
			if !stdlibSeen[f.OSV] {
				stdlibSeen[f.OSV] = true
				res.stdlib = append(res.stdlib, f.OSV)
			}
			continue
		}
		if !blockingSeen[f.OSV] {
			blockingSeen[f.OSV] = true
			res.blocking = append(res.blocking, f.OSV)
		}
	}
	return res, nil
}

package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

// VersionStaleness reports sparkwing-ecosystem dependencies that have fallen behind
// into the bitwing findings ledger. Not a git hook: staleness is clocked by whoever
// cuts the next release, so no push can clear it. Run it on a schedule.
type VersionStaleness struct{ sparkwing.Base }

func (VersionStaleness) ShortHelp() string {
	return "Report sparkwing-ecosystem dependency staleness as findings"
}

func (VersionStaleness) Help() string {
	return "Scans every committed go.mod for sparkwing-ecosystem dependencies " +
		"that are behind their latest release, or whose local replace checkout " +
		"is behind origin/main, and records the result as one audit run in the " +
		"bitwing findings ledger. Non-blocking by design: staleness is clocked " +
		"by an external publisher, so it is a finding rather than a gate " +
		"failure. The blocking half -- pins that breach the major-version cap " +
		"-- stays in the pre-push gate. A scan that cannot reach the proxy " +
		"records no verdict and fails, because the ledger would read a blind " +
		"run as an all-clear."
}

func (VersionStaleness) Examples() []sparkwing.Example {
	return []sparkwing.Example{
		{Comment: "Report dependency staleness now", Command: "sparkwing run version-staleness"},
	}
}

func (v *VersionStaleness) Plan(_ context.Context, plan *sparkwing.Plan, _ sparkwing.NoInputs, rc sparkwing.RunContext) error {
	sparkwing.Job(plan, rc.Pipeline, v).Requires("host=desktop")
	return nil
}

func (v *VersionStaleness) Work(w *sparkwing.Work) (*sparkwing.WorkStep, error) {
	sparkwing.Step(w, "report", reportVersionStaleness)
	return nil, nil
}

// stalenessSource scopes a run; changing it orphans every finding already recorded.
const stalenessSource = "version-staleness"

// harnessSource is separate because the ledger resolves by omission within a source.
const harnessSource = stalenessSource + ":harness"

const (
	scanAttempts = 3
	scanBackoff  = 3 * time.Second
)

// ledgerFinding is the JSON `bitwing finding record` consumes.
type ledgerFinding struct {
	Fingerprint string `json:"fingerprint"`
	Severity    string `json:"severity"`
	Title       string `json:"title"`
	Detail      string `json:"detail"`
}

type scanner func(ctx context.Context, root string) ([]VersionProblem, error)

// recorder applies one run to one source; open findings the run omits are resolved.
type recorder func(ctx context.Context, source string, findings []ledgerFinding) error

func reportVersionStaleness(ctx context.Context) error {
	root := sparkwing.WorkDir()
	return runVersionStaleness(ctx, root, withRetry(CheckVersionsFreshness, scanAttempts, scanBackoff), ledgerRecorder(root))
}

// runVersionStaleness refuses to record a blind scan: resolve-by-omission would close
// every real finding, so it files against the harness and fails instead.
func runVersionStaleness(ctx context.Context, root string, scan scanner, record recorder) error {
	problems, err := scan(ctx, root)
	if err != nil {
		return err
	}
	for _, p := range problems {
		sparkwing.Info(ctx, "%s: %s", p.Kind, p)
	}
	if blind := harnessFindings(problems); len(blind) > 0 {
		if err := record(ctx, harnessSource, blind); err != nil {
			return err
		}
		return fmt.Errorf("dependency freshness: %d watched module(s) could not be scanned, so no verdict was recorded (see the %s findings)",
			len(blind), harnessSource)
	}
	if len(problems) == 0 {
		sparkwing.Info(ctx, "dependency freshness: every watched module is current")
	}
	if err := record(ctx, stalenessSource, stalenessFindings(problems)); err != nil {
		return err
	}
	// safety: the scan ran, so whatever blinded an earlier one has cleared.
	return record(ctx, harnessSource, nil)
}

func withRetry(scan scanner, attempts int, backoff time.Duration) scanner {
	return func(ctx context.Context, root string) ([]VersionProblem, error) {
		for attempt := 1; ; attempt++ {
			problems, err := scan(ctx, root)
			if err != nil || !anyUnresolved(problems) || attempt >= attempts {
				return problems, err
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}
	}
}

func anyUnresolved(problems []VersionProblem) bool {
	for _, p := range problems {
		if p.Kind == Unresolved {
			return true
		}
	}
	return false
}

func stalenessFindings(problems []VersionProblem) []ledgerFinding {
	out := make([]ledgerFinding, 0, len(problems))
	for _, p := range problems {
		if p.Kind == Unresolved {
			continue
		}
		out = append(out, ledgerFinding{
			Fingerprint: stalenessFingerprint(p),
			Severity:    stalenessSeverity(p.Kind),
			Title:       stalenessTitle(p),
			Detail:      p.Detail,
		})
	}
	return out
}

// harnessFindings files one per module, so an unreachable module and a whole-proxy
// outage never share a fingerprint.
func harnessFindings(problems []VersionProblem) []ledgerFinding {
	out := make([]ledgerFinding, 0)
	for _, p := range problems {
		if p.Kind != Unresolved {
			continue
		}
		out = append(out, ledgerFinding{
			Fingerprint: harnessSource + ":" + p.ModFile + ":" + p.Module,
			Severity:    "medium",
			Title:       fmt.Sprintf("%s could not be scanned in %s", p.Module, p.ModFile),
			Detail: p.Detail + "\n\nNo staleness verdict was recorded for this run: the ledger " +
				"resolves findings a run omits, so recording a scan that saw nothing would mark " +
				"every open staleness finding resolved.",
		})
	}
	return out
}

// stalenessFingerprint keys on go.mod and module, never versions, so a bump that is
// still behind refreshes the finding rather than minting a sibling.
func stalenessFingerprint(p VersionProblem) string {
	return stalenessSource + ":" + p.ModFile + ":" + p.Module
}

func stalenessSeverity(kind ProblemKind) string {
	if kind == PolicyBreach {
		return "medium"
	}
	return "low"
}

func stalenessTitle(p VersionProblem) string {
	if p.Kind == PolicyBreach {
		return fmt.Sprintf("%s breaches version policy in %s", p.Module, p.ModFile)
	}
	return fmt.Sprintf("%s is behind in %s", p.Module, p.ModFile)
}

// ledgerRecorder fails the run when bitwing is absent: the ledger is the only place
// this audit's result exists.
func ledgerRecorder(root string) recorder {
	return func(ctx context.Context, source string, findings []ledgerFinding) error {
		if _, err := exec.LookPath("bitwing"); err != nil {
			return fmt.Errorf("bitwing not on PATH: this audit reports only through the ledger, so it has no result to deliver: %w", err)
		}
		if findings == nil {
			// safety: nil marshals to null, which the ledger cannot read as a run.
			findings = []ledgerFinding{}
		}
		payload, err := json.Marshal(findings)
		if err != nil {
			return fmt.Errorf("encode findings: %w", err)
		}
		cmd := exec.CommandContext(ctx, "bitwing", "finding", "record", "--source", source)
		cmd.Dir = root
		cmd.Stdin = bytes.NewReader(payload)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("record %s findings: %w: %s", source, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
}

func init() {
	sparkwing.Register("VersionStaleness", func() sparkwing.Pipeline[sparkwing.NoInputs] { return &VersionStaleness{} })
}

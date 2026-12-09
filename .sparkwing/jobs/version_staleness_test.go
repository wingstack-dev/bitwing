package jobs

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sparkwing-dev/sparkwing/sparkwingtest"
)

type recordedRun struct {
	source   string
	findings []ledgerFinding
}

// fakeLedger collects runs instead of shelling out to bitwing.
type fakeLedger struct {
	runs []recordedRun
	err  error
}

func (l *fakeLedger) record(_ context.Context, source string, findings []ledgerFinding) error {
	l.runs = append(l.runs, recordedRun{source: source, findings: findings})
	return l.err
}

func (l *fakeLedger) runsFor(source string) []recordedRun {
	var out []recordedRun
	for _, r := range l.runs {
		if r.source == source {
			out = append(out, r)
		}
	}
	return out
}

func staticScan(problems []VersionProblem, err error) scanner {
	return func(context.Context, string) ([]VersionProblem, error) { return problems, err }
}

// The ledger resolves any open finding a run omits, so a scan that could not
// reach the proxy must not write a staleness run at all.
func TestABlindScanRecordsNoStalenessRun(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	ledger := &fakeLedger{}
	blind := []VersionProblem{{
		ModFile: "go.mod", Module: sparkwingModule, Kind: Unresolved,
		Detail: "cannot resolve latest version (exit status 1)",
	}}

	err := runVersionStaleness(commandCtx, t.TempDir(), staticScan(blind, nil), ledger.record)
	if err == nil {
		t.Fatal("an audit that could not run must not report success")
	}
	if got := ledger.runsFor(stalenessSource); len(got) != 0 {
		t.Fatalf("recorded %d staleness run(s), want 0: %+v", len(got), got)
	}
	harness := ledger.runsFor(harnessSource)
	if len(harness) != 1 || len(harness[0].findings) != 1 {
		t.Fatalf("want one harness finding, got %+v", harness)
	}
	if !strings.Contains(harness[0].findings[0].Detail, "cannot resolve latest version") {
		t.Fatalf("the harness finding must carry what happened, got %q", harness[0].findings[0].Detail)
	}
}

// The resolved half must not be recorded on its own: the run would resolve the
// unscanned module's finding by omitting it.
func TestAPartiallyBlindScanRecordsNoStalenessRun(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	ledger := &fakeLedger{}
	mixed := []VersionProblem{
		{ModFile: "go.mod", Module: sparkwingModule, Kind: Staleness, Detail: "pinned at v0.19.0 but v0.22.0 is available"},
		{ModFile: "backend/go.mod", Module: sparksCoreModule, Kind: Unresolved, Detail: "cannot resolve latest version"},
	}

	if err := runVersionStaleness(commandCtx, t.TempDir(), staticScan(mixed, nil), ledger.record); err == nil {
		t.Fatal("a partially blind audit must not report success")
	}
	if got := ledger.runsFor(stalenessSource); len(got) != 0 {
		t.Fatalf("recorded %d staleness run(s), want 0: %+v", len(got), got)
	}
}

// Resolving harness findings left by earlier blind runs takes an explicit
// empty harness run.
func TestACompletedScanRecordsBothTheVerdictAndAnEmptyHarnessRun(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	ledger := &fakeLedger{}
	stale := []VersionProblem{{
		ModFile: "go.mod", Module: sparkwingModule, Kind: Staleness,
		Detail: "pinned at v0.19.0 but v0.22.0 is available",
	}}

	if err := runVersionStaleness(commandCtx, t.TempDir(), staticScan(stale, nil), ledger.record); err != nil {
		t.Fatalf("a staleness verdict is a finding, not a run failure: %v", err)
	}
	verdict := ledger.runsFor(stalenessSource)
	if len(verdict) != 1 || len(verdict[0].findings) != 1 {
		t.Fatalf("want one staleness finding, got %+v", verdict)
	}
	harness := ledger.runsFor(harnessSource)
	if len(harness) != 1 || len(harness[0].findings) != 0 {
		t.Fatalf("want one empty harness run, got %+v", harness)
	}
}

func TestACleanScanStillRecordsARun(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	ledger := &fakeLedger{}

	if err := runVersionStaleness(commandCtx, t.TempDir(), staticScan(nil, nil), ledger.record); err != nil {
		t.Fatalf("a clean audit must succeed: %v", err)
	}
	verdict := ledger.runsFor(stalenessSource)
	if len(verdict) != 1 {
		t.Fatalf("want one staleness run, got %+v", verdict)
	}
	if verdict[0].findings == nil {
		t.Fatal("a clean run must still be recordable, which an omitted (nil) run is not")
	}
}

func TestALedgerWriteFailureFailsTheRun(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	ledger := &fakeLedger{err: errors.New("db locked")}

	if err := runVersionStaleness(commandCtx, t.TempDir(), staticScan(nil, nil), ledger.record); err == nil {
		t.Fatal("a run whose result never reached the ledger must not report success")
	}
}

func TestWithRetryStopsAtTheFirstCompleteScan(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	calls := 0
	scan := withRetry(func(context.Context, string) ([]VersionProblem, error) {
		calls++
		return nil, nil
	}, 3, 0)

	if _, err := scan(commandCtx, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("scanned %d times, want 1", calls)
	}
}

// A proxy blip on one attempt is not an audit that could not run.
func TestWithRetryRescansWhileTheScanIsBlind(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	calls := 0
	scan := withRetry(func(context.Context, string) ([]VersionProblem, error) {
		calls++
		if calls < 3 {
			return []VersionProblem{{Module: sparkwingModule, Kind: Unresolved}}, nil
		}
		return nil, nil
	}, 3, 0)

	problems, err := scan(commandCtx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("scanned %d times, want 3", calls)
	}
	if len(problems) != 0 {
		t.Fatalf("the last scan's result wins, got %+v", problems)
	}
}

func TestWithRetryGivesUpAfterTheLastAttempt(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	calls := 0
	scan := withRetry(func(context.Context, string) ([]VersionProblem, error) {
		calls++
		return []VersionProblem{{Module: sparkwingModule, Kind: Unresolved}}, nil
	}, 2, 0)

	problems, err := scan(commandCtx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("scanned %d times, want 2", calls)
	}
	if !anyUnresolved(problems) {
		t.Fatal("a scan still blind at the last attempt must report as blind")
	}
}

func TestAnUnreachableProxyRecordsNoStalenessRun(t *testing.T) {
	commandHost := sparkwingtest.New(sparkwingtest.Options{})
	t.Cleanup(func() { _ = commandHost.Close() })
	commandCtx := commandHost.Context(t.Context())

	t.Setenv("GOPROXY", "off")
	root := t.TempDir()
	gitInit(t, root)
	writeFile(t, filepath.Join(root, "go.mod"), modWithSparkwingPin("v0.19.0"))
	ledger := &fakeLedger{}

	err := runVersionStaleness(commandCtx, root, withRetry(CheckVersionsFreshness, 2, 0), ledger.record)
	if err == nil {
		t.Fatal("a scan with no proxy must not report success")
	}
	if got := ledger.runsFor(stalenessSource); len(got) != 0 {
		t.Fatalf("recorded %d staleness run(s), want 0: %+v", len(got), got)
	}
	if got := ledger.runsFor(harnessSource); len(got) != 1 || len(got[0].findings) != 1 {
		t.Fatalf("want one harness finding, got %+v", got)
	}
}

func TestStalenessFingerprintIsIndependentOfTheVersionsInvolved(t *testing.T) {
	behindOne := VersionProblem{
		ModFile: ".sparkwing/go.mod", Module: sparkwingModule, Kind: Staleness,
		Detail: "pinned at v0.19.0 but v0.22.0 is available",
	}
	behindLess := behindOne
	behindLess.Detail = "pinned at v0.20.0 but v0.22.0 is available"

	if stalenessFingerprint(behindOne) != stalenessFingerprint(behindLess) {
		t.Fatal("the same module in the same go.mod must keep one fingerprint across bumps")
	}
}

func TestStalenessFingerprintSeparatesModulesAndModFiles(t *testing.T) {
	base := VersionProblem{ModFile: ".sparkwing/go.mod", Module: sparkwingModule, Kind: Staleness}
	otherModFile := base
	otherModFile.ModFile = "backend/go.mod"
	otherModule := base
	otherModule.Module = sparksCoreModule

	if stalenessFingerprint(base) == stalenessFingerprint(otherModFile) {
		t.Fatal("the same module in two go.mod files must be two findings")
	}
	if stalenessFingerprint(base) == stalenessFingerprint(otherModule) {
		t.Fatal("two modules in the same go.mod must be two findings")
	}
}

func TestHarnessFingerprintsAreDisjointFromStalenessFingerprints(t *testing.T) {
	p := VersionProblem{ModFile: "go.mod", Module: sparkwingModule, Kind: Unresolved, Detail: "no proxy"}
	got := harnessFindings([]VersionProblem{p})
	if len(got) != 1 {
		t.Fatalf("got %d harness findings, want 1", len(got))
	}
	stale := p
	stale.Kind = Staleness
	if got[0].Fingerprint == stalenessFingerprint(stale) {
		t.Fatal("a harness finding and a staleness finding for the same module must not share a fingerprint")
	}
}

func TestStalenessFindingsRankPolicyBreachesAboveStaleness(t *testing.T) {
	got := stalenessFindings([]VersionProblem{
		{ModFile: "go.mod", Module: sparkwingModule, Kind: Staleness, Detail: "behind"},
		{ModFile: "backend/go.mod", Module: sparkwingModule, Kind: PolicyBreach, Detail: "above cap"},
	})
	if len(got) != 2 {
		t.Fatalf("got %d findings, want 2", len(got))
	}
	if got[0].Severity != "low" {
		t.Fatalf("staleness severity = %q, want low", got[0].Severity)
	}
	if got[1].Severity != "medium" {
		t.Fatalf("policy-breach severity = %q, want medium", got[1].Severity)
	}
	if !strings.Contains(got[1].Title, "policy") {
		t.Fatalf("a policy breach must be titled as one, got %q", got[1].Title)
	}
}

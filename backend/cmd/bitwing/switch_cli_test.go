package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"

	_ "modernc.org/sqlite"
)

// writeLedger builds the ticket tables backup pull compares, with one ticket
// updated at the given instant (empty leaves the table empty).
func writeLedger(t *testing.T, path, updatedAt string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, s := range []string{
		`CREATE TABLE tickets (id INTEGER PRIMARY KEY, updated_at TEXT)`,
		`CREATE TABLE ticket_events (id INTEGER PRIMARY KEY, created_at TEXT)`,
		`CREATE TABLE ticket_comments (id INTEGER PRIMARY KEY, created_at TEXT)`,
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	if updatedAt != "" {
		if _, err := db.Exec(`INSERT INTO tickets (updated_at) VALUES (?)`, updatedAt); err != nil {
			t.Fatal(err)
		}
	}
}

func ledgerActivity(t *testing.T, path string) string {
	t.Helper()
	a, err := backup.LatestActivity(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if !a.Found {
		return ""
	}
	return a.At.UTC().Format("2006-01-02T15:04:05Z")
}

// pullFixture points HOME at a temp dir, writes the offsite snapshot the
// download command copies, and returns the live database path.
func pullFixture(t *testing.T, offsiteActivity, localActivity string) (dbPath string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")
	offsite := filepath.Join(home, "offsite.db")
	writeLedger(t, offsite, offsiteActivity)
	cfg := bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{DownloadCommand: "cp " + offsite + " {}"}}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	dbPath = filepath.Join(home, ".bitwing", "bitwing.db")
	if localActivity != "" {
		writeLedger(t, dbPath, localActivity)
	}
	return dbPath
}

func setHold(t *testing.T, path, state, holder string) {
	t.Helper()
	if err := backup.WriteHold(context.Background(), path, backup.Hold{State: state, Holder: holder}); err != nil {
		t.Fatal(err)
	}
}

func readHold(t *testing.T, path string) backup.Hold {
	t.Helper()
	h, err := backup.ReadHold(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestBackupPullRefusesASnapshotAnotherMachineHolds(t *testing.T) {
	dbPath := pullFixture(t, "2026-09-08T10:00:00Z", "")
	setHold(t, filepath.Join(os.Getenv("HOME"), "offsite.db"), backup.HoldHeld, "desktop")

	_, err := runCLI(t, backupCmd(), "pull")
	if err == nil || !strings.Contains(err.Error(), "still held by desktop") {
		t.Fatalf("pull of a held ledger: %v", err)
	}
	if _, statErr := os.Stat(dbPath); statErr == nil {
		t.Error("refused pull installed the snapshot anyway")
	}

	out := mustRunCLI(t, backupCmd(), "pull", "--force", "-o", "json")
	var got backupPulled
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.TakenFrom != "desktop" {
		t.Errorf("forced take did not name the previous holder: %+v", got)
	}
	if h := readHold(t, dbPath); !h.HeldBy(backup.HostName()) {
		t.Errorf("after a take this machine should hold the ledger, got %+v", h)
	}
}

func TestBackupPullTakesAReleasedOrOwnOrLegacySnapshot(t *testing.T) {
	for name, prep := range map[string]func(offsite string){
		"released": func(o string) { setHold(t, o, backup.HoldReleased, "desktop") },
		"own hold": func(o string) { setHold(t, o, backup.HoldHeld, backup.HostName()) },
		"legacy":   func(string) {},
	} {
		t.Run(name, func(t *testing.T) {
			dbPath := pullFixture(t, "2026-09-08T10:00:00Z", "")
			prep(filepath.Join(os.Getenv("HOME"), "offsite.db"))
			mustRunCLI(t, backupCmd(), "pull", "-o", "plain")
			if h := readHold(t, dbPath); !h.HeldBy(backup.HostName()) {
				t.Errorf("hold after pull = %+v", h)
			}
		})
	}
}

func TestBackupRunReleaseMarksTheLedgerAndRefusesForeignHolds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")
	dbPath := filepath.Join(home, ".bitwing", "bitwing.db")
	writeLedger(t, dbPath, "2026-09-08T10:00:00Z")
	setHold(t, dbPath, backup.HoldHeld, backup.HostName())

	mustRunCLI(t, backupCmd(), "run", "--release", "-o", "json")
	if h := readHold(t, dbPath); !h.Released() || h.Holder != backup.HostName() {
		t.Errorf("hold after release = %+v", h)
	}
	snaps, err := backup.List(filepath.Join(home, ".bitwing", "backups"))
	if err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots = %v, %v", snaps, err)
	}
	if h := readHold(t, snaps[0].Path); !h.Released() {
		t.Errorf("the snapshot does not carry the release: %+v", h)
	}

	setHold(t, dbPath, backup.HoldHeld, "elsewhere")
	if _, err := runCLI(t, backupCmd(), "run", "--release"); err == nil || !strings.Contains(err.Error(), "held by elsewhere") {
		t.Errorf("releasing a foreign hold: %v", err)
	}
	mustRunCLI(t, backupCmd(), "run", "--release", "--force", "-o", "plain")
	if h := readHold(t, dbPath); !h.Released() {
		t.Errorf("forced release = %+v", h)
	}
}

func TestBackupRunClaimsAnUnmarkedLedgerAndKeepsOthersLocal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")
	dbPath := filepath.Join(home, ".bitwing", "bitwing.db")
	writeLedger(t, dbPath, "2026-09-08T10:00:00Z")
	dest := filepath.Join(home, "bucket")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := bitwingconfig.Save(bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{UploadCommand: "cp {} " + dest + "/"}}); err != nil {
		t.Fatal(err)
	}
	uploads := func() int {
		entries, _ := os.ReadDir(dest)
		return len(entries)
	}

	out := mustRunCLI(t, backupCmd(), "run", "-o", "json")
	var ran backupRan
	if err := json.Unmarshal([]byte(out), &ran); err != nil {
		t.Fatal(err)
	}
	if !ran.Uploaded || ran.UploadSkipped != "" || uploads() != 2 {
		t.Errorf("unmarked ledger run = %+v, uploads %d", ran, uploads())
	}
	if h := readHold(t, dbPath); !h.HeldBy(backup.HostName()) {
		t.Errorf("run did not claim the unmarked ledger: %+v", h)
	}

	for name, hold := range map[string]backup.Hold{
		"released here":  {State: backup.HoldReleased, Holder: backup.HostName()},
		"held elsewhere": {State: backup.HoldHeld, Holder: "desktop"},
	} {
		setHold(t, dbPath, hold.State, hold.Holder)
		before := uploads()
		out := mustRunCLI(t, backupCmd(), "run", "-o", "json")
		var ran backupRan
		if err := json.Unmarshal([]byte(out), &ran); err != nil {
			t.Fatal(err)
		}
		if ran.Uploaded || ran.UploadSkipped == "" || uploads() != before {
			t.Errorf("%s: run = %+v, uploads %d -> %d", name, ran, before, uploads())
		}
		if h := readHold(t, dbPath); h != hold && !(h.State == hold.State && h.Holder == hold.Holder) {
			t.Errorf("%s: run changed the hold to %+v", name, h)
		}
	}
}

func TestBackupPullInstallsANewerSnapshot(t *testing.T) {
	dbPath := pullFixture(t, "2026-09-08T10:00:00Z", "2026-09-07T10:00:00Z")

	out := mustRunCLI(t, backupCmd(), "pull", "-o", "json")
	var got backupPulled
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("pull output is not JSON: %v\n%s", err, out)
	}
	if got.Forced || got.SnapshotActivity != "2026-09-08T10:00:00Z" || got.LocalActivity != "2026-09-07T10:00:00Z" {
		t.Errorf("pull result = %+v", got)
	}
	if act := ledgerActivity(t, dbPath); act != "2026-09-08T10:00:00Z" {
		t.Errorf("live database activity after pull = %q", act)
	}
	if !strings.HasPrefix(filepath.Base(got.Snapshot), "bitwing-") {
		t.Errorf("pulled snapshot %q is not named like a snapshot", got.Snapshot)
	}
	snaps, err := backup.List(filepath.Join(filepath.Dir(dbPath), "backups"))
	if err != nil || len(snaps) != 1 {
		t.Errorf("backup list after pull = %v, %v", snaps, err)
	}
}

func TestBackupPullRefusesToDiscardNewerLocalWorkUnlessForced(t *testing.T) {
	dbPath := pullFixture(t, "2026-09-07T10:00:00Z", "2026-09-08T10:00:00Z")

	_, err := runCLI(t, backupCmd(), "pull", "-o", "json")
	if err == nil || !strings.Contains(err.Error(), "newer than the snapshot") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("pull over newer local work: err = %v", err)
	}
	if act := ledgerActivity(t, dbPath); act != "2026-09-08T10:00:00Z" {
		t.Errorf("refused pull changed the live database: activity %q", act)
	}

	out := mustRunCLI(t, backupCmd(), "pull", "--force", "-o", "json")
	var got backupPulled
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("forced pull output: %v\n%s", err, out)
	}
	if !got.Forced || got.Rescue == "" {
		t.Errorf("forced pull did not report the discard and its rescue: %+v", got)
	}
	if act := ledgerActivity(t, dbPath); act != "2026-09-07T10:00:00Z" {
		t.Errorf("forced pull activity = %q", act)
	}
	if act := ledgerActivity(t, got.Rescue); act != "2026-09-08T10:00:00Z" {
		t.Errorf("rescue snapshot activity = %q, want the discarded ledger", act)
	}
}

func TestBackupPullGuardsNonTicketWork(t *testing.T) {
	dbPath := pullFixture(t, "2026-09-07T10:00:00Z", "2026-09-01T10:00:00Z")
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE groups (id INTEGER PRIMARY KEY, updated_at TEXT)`,
		`INSERT INTO groups (updated_at) VALUES ('2026-09-08T10:00:00Z')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()

	_, err = runCLI(t, backupCmd(), "pull")
	if err == nil || !strings.Contains(err.Error(), "2026-09-08T10:00:00Z") {
		t.Errorf("a newer group did not block the pull: %v", err)
	}
}

func TestBackupPullLeavesNothingBehindWhenTheDownloadFailsLate(t *testing.T) {
	pullFixture(t, "2026-09-07T10:00:00Z", "")
	cfg, err := bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Backup.DownloadCommand = "printf junk > {} && exit 3"
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}

	if _, err := runCLI(t, backupCmd(), "pull"); err == nil {
		t.Fatal("a failing download command was accepted")
	}
	dir := filepath.Join(os.Getenv("HOME"), ".bitwing", "backups")
	if snaps, _ := backup.List(dir); len(snaps) != 0 {
		t.Errorf("a failed download counts as a snapshot: %v", snaps)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 0 {
		t.Errorf("a failed download left files: %v", left)
	}
}

func TestBackupPullOntoAFreshMachine(t *testing.T) {
	dbPath := pullFixture(t, "2026-09-08T10:00:00Z", "")

	mustRunCLI(t, backupCmd(), "pull", "-o", "plain")
	if act := ledgerActivity(t, dbPath); act != "2026-09-08T10:00:00Z" {
		t.Errorf("fresh machine activity = %q", act)
	}
}

func TestBackupPullNeedsADownloadCommandAndARealDatabase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")

	if _, err := runCLI(t, backupCmd(), "pull"); err == nil || !strings.Contains(err.Error(), "backup-download-command") {
		t.Errorf("pull without a download command: %v", err)
	}

	junk := filepath.Join(home, "junk.db")
	if err := os.WriteFile(junk, []byte("not a database"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{DownloadCommand: "cp " + junk + " {}"}}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, backupCmd(), "pull"); err == nil || !strings.Contains(err.Error(), "not a bitwing database") {
		t.Errorf("pull of a non-database: %v", err)
	}
	if snaps, _ := backup.List(filepath.Join(home, ".bitwing", "backups")); len(snaps) != 0 {
		t.Errorf("a rejected download was kept: %v", snaps)
	}

	cfg.Backup.DownloadCommand = "true"
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, backupCmd(), "pull"); err == nil || !strings.Contains(err.Error(), "wrote nothing") {
		t.Errorf("pull whose command wrote nothing: %v", err)
	}
}

func TestBackupRunUploadsTheLatestAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BITWING_DB", "")
	writeLedger(t, filepath.Join(home, ".bitwing", "bitwing.db"), "2026-09-08T10:00:00Z")
	dest := filepath.Join(home, "bucket")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{UploadCommand: "cp {} " + dest + "/"}}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}

	mustRunCLI(t, backupCmd(), "run", "-o", "json")

	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 2 || !strings.HasPrefix(names[0], "bitwing-") || names[1] != backup.LatestAlias {
		t.Errorf("uploaded names = %v, want a timestamped snapshot and %s", names, backup.LatestAlias)
	}
	if act := ledgerActivity(t, filepath.Join(dest, backup.LatestAlias)); act != "2026-09-08T10:00:00Z" {
		t.Errorf("latest alias activity = %q", act)
	}
	if entries, _ := os.ReadDir(filepath.Join(home, ".bitwing", "backups")); len(entries) != 1 {
		t.Errorf("scratch alias directory leaked into backups: %v", entries)
	}
}

func recordSteps(t *testing.T, fail string) *[]string {
	t.Helper()
	var steps []string
	prev := switchStep
	switchStep = func(_ context.Context, out io.Writer, args ...string) error {
		line := strings.Join(args, " ")
		steps = append(steps, line)
		if fail != "" && strings.HasPrefix(line, fail) {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	t.Cleanup(func() { switchStep = prev })
	return &steps
}

func switchFixture(t *testing.T, cfg bitwingconfig.Config) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BITWING_DB", "")
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
}

// ownerFixture is switchFixture plus a ledger this machine holds.
func ownerFixture(t *testing.T, cfg bitwingconfig.Config) string {
	t.Helper()
	switchFixture(t, cfg)
	dbPath := filepath.Join(os.Getenv("HOME"), ".bitwing", "bitwing.db")
	writeLedger(t, dbPath, "2026-09-08T10:00:00Z")
	setHold(t, dbPath, backup.HoldHeld, backup.HostName())
	return dbPath
}

func TestSwitchToLocalPullsThenServes(t *testing.T) {
	switchFixture(t, clientOf("desktop", bitwingconfig.BackupConfig{DownloadCommand: "fetch {}"}))
	steps := recordSteps(t, "")

	out := mustRunCLI(t, switchCmd(), "--profile", "local", "-o", "json")
	var got switchReport
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("switch output: %v\n%s", err, out)
	}
	want := "serve stop|backup pull|profile use local|serve start"
	if strings.Join(*steps, "|") != want {
		t.Errorf("steps = %v, want %s", *steps, want)
	}
	if got.Role != "owner" || got.Profile != "local" {
		t.Errorf("report = %+v", got)
	}
}

// clientOf is the config of a machine routing to host, the state a switch
// to local starts from.
func clientOf(host string, backup bitwingconfig.BackupConfig) bitwingconfig.Config {
	return bitwingconfig.Config{
		Backup:   backup,
		Profile:  host,
		Profiles: map[string]bitwingconfig.Profile{host: {Transport: "http", HTTP: &bitwingconfig.HTTPRemote{URL: "http://" + host + ":3201"}}},
	}
}

func TestSwitchToLocalForcePassesThroughToPull(t *testing.T) {
	switchFixture(t, clientOf("desktop", bitwingconfig.BackupConfig{DownloadCommand: "fetch {}"}))
	steps := recordSteps(t, "")

	mustRunCLI(t, switchCmd(), "--profile", "local", "--force", "-o", "plain")
	if !strings.Contains(strings.Join(*steps, "|"), "backup pull --force") {
		t.Errorf("steps = %v", *steps)
	}
}

func TestSwitchHandsOffThroughSnapshotThenRoutes(t *testing.T) {
	ownerFixture(t, bitwingconfig.Config{
		Backup: bitwingconfig.BackupConfig{UploadCommand: "ship {}"},
		Profiles: map[string]bitwingconfig.Profile{
			"desktop": {Transport: "http", HTTP: &bitwingconfig.HTTPRemote{URL: "http://desktop:3201"}},
		},
	})
	steps := recordSteps(t, "")

	out := mustRunCLI(t, switchCmd(), "--profile", "desktop", "-o", "json")
	var got switchReport
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("switch output: %v\n%s", err, out)
	}
	want := "serve stop|profile use desktop|backup run --release"
	if strings.Join(*steps, "|") != want {
		t.Errorf("steps = %v, want %s", *steps, want)
	}
	if got.Role != "client" || got.URL != "http://desktop:3201" {
		t.Errorf("report = %+v", got)
	}
}

func TestSwitchHandoffForcePassesThroughToRelease(t *testing.T) {
	ownerFixture(t, bitwingconfig.Config{
		Backup: bitwingconfig.BackupConfig{UploadCommand: "ship {}"},
		Profiles: map[string]bitwingconfig.Profile{
			"desktop": {Transport: "http", HTTP: &bitwingconfig.HTTPRemote{URL: "http://desktop:3201"}},
		},
	})
	steps := recordSteps(t, "")
	mustRunCLI(t, switchCmd(), "--profile", "desktop", "--force", "-o", "plain")
	if want := "serve stop|profile use desktop --force|backup run --release --force"; strings.Join(*steps, "|") != want {
		t.Errorf("steps = %v, want %s", *steps, want)
	}
}

func TestSwitchUnmarkedLocalLedgerCountsAsHeldForAHandoff(t *testing.T) {
	switchFixture(t, bitwingconfig.Config{
		Backup: bitwingconfig.BackupConfig{UploadCommand: "ship {}"},
		Profiles: map[string]bitwingconfig.Profile{
			"desktop": {Transport: "http", HTTP: &bitwingconfig.HTTPRemote{URL: "http://desktop:3201"}},
		},
	})
	writeLedger(t, filepath.Join(os.Getenv("HOME"), ".bitwing", "bitwing.db"), "2026-09-08T10:00:00Z")
	steps := recordSteps(t, "")
	mustRunCLI(t, switchCmd(), "--profile", "desktop", "-o", "plain")
	if want := "serve stop|profile use desktop|backup run --release"; strings.Join(*steps, "|") != want {
		t.Errorf("steps = %v, want %s", *steps, want)
	}
}

func TestSwitchToLocalKeepLocalPassesThroughToPull(t *testing.T) {
	switchFixture(t, clientOf("desktop", bitwingconfig.BackupConfig{DownloadCommand: "fetch {}"}))
	steps := recordSteps(t, "")
	mustRunCLI(t, switchCmd(), "--profile", "local", "--keep-local", "-o", "plain")
	if !strings.Contains(strings.Join(*steps, "|"), "backup pull --keep-local") {
		t.Errorf("steps = %v", *steps)
	}
}

func TestBackupPullKeepLocalClaimsANewerLedgerUnlessHeldElsewhere(t *testing.T) {
	dbPath := pullFixture(t, "2026-09-07T10:00:00Z", "2026-09-08T10:00:00Z")
	offsite := filepath.Join(os.Getenv("HOME"), "offsite.db")
	setHold(t, offsite, backup.HoldReleased, "desktop")

	out := mustRunCLI(t, backupCmd(), "pull", "--keep-local", "-o", "json")
	var got backupPulled
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if !got.KeptLocal || ledgerActivity(t, dbPath) != "2026-09-08T10:00:00Z" || !readHold(t, dbPath).HeldBy(backup.HostName()) {
		t.Errorf("keep-local: %+v, activity %s, hold %+v", got, ledgerActivity(t, dbPath), readHold(t, dbPath))
	}

	setHold(t, offsite, backup.HoldHeld, "desktop")
	if _, err := runCLI(t, backupCmd(), "pull", "--keep-local"); err == nil || !strings.Contains(err.Error(), "desktop holds the offsite one") {
		t.Errorf("keep-local against a held snapshot: %v", err)
	}
}

func TestSwitchAsAClientOnlyReroutes(t *testing.T) {
	cfg := clientOf("laptop", bitwingconfig.BackupConfig{})
	cfg.Profiles["desktop"] = bitwingconfig.Profile{Transport: "http", HTTP: &bitwingconfig.HTTPRemote{URL: "http://desktop:3201"}}
	switchFixture(t, cfg)
	steps := recordSteps(t, "")

	mustRunCLI(t, switchCmd(), "--profile", "desktop", "--force", "-o", "plain")
	if want := "serve stop|profile use desktop --force"; strings.Join(*steps, "|") != want {
		t.Errorf("steps = %v, want %s", *steps, want)
	}
}

func TestSwitchToTheActiveProfileIsANoOp(t *testing.T) {
	switchFixture(t, clientOf("desktop", bitwingconfig.BackupConfig{}))
	steps := recordSteps(t, "")

	out := mustRunCLI(t, switchCmd(), "--profile", "desktop", "-o", "json")
	var got switchReport
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("switch output: %v\n%s", err, out)
	}
	if !got.Unchanged || got.Role != "client" || len(got.Steps) != 0 || len(*steps) != 0 {
		t.Errorf("report = %+v, steps run = %v", got, *steps)
	}

	if err := bitwingconfig.Save(bitwingconfig.Config{}); err != nil {
		t.Fatal(err)
	}
	writeLedger(t, filepath.Join(os.Getenv("HOME"), ".bitwing", "bitwing.db"), "2026-09-08T10:00:00Z")
	out = mustRunCLI(t, switchCmd(), "--profile", "local", "-o", "json")
	got = switchReport{}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Unchanged || got.Role != "owner" || len(*steps) != 0 {
		t.Errorf("local no-op: report=%+v steps=%v", got, *steps)
	}
}

func TestSwitchChecksPreconditionsBeforeAnyStep(t *testing.T) {
	desktop := map[string]bitwingconfig.Profile{
		"desktop": {Transport: "http", HTTP: &bitwingconfig.HTTPRemote{URL: "http://desktop:3201"}},
	}
	owner := bitwingconfig.Config{Profiles: desktop}
	client := clientOf("desktop", bitwingconfig.BackupConfig{})
	client.Profiles = desktop
	cases := []struct {
		cfg     bitwingconfig.Config
		holds   bool
		profile string
		want    string
	}{
		{client, false, "local", "backup-download-command"},
		{owner, true, "desktop", "backup-upload-command"},
		{owner, false, "nowhere", "not defined"},
	}
	steps := recordSteps(t, "")
	for _, c := range cases {
		if c.holds {
			ownerFixture(t, c.cfg)
		} else {
			switchFixture(t, c.cfg)
		}
		_, err := runCLI(t, switchCmd(), "--profile", c.profile)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("switch --profile %s: err = %v, want %q", c.profile, err, c.want)
		}
	}
	if len(*steps) != 0 {
		t.Errorf("a refused switch ran steps: %v", *steps)
	}
	if _, err := runCLI(t, switchCmd()); err == nil || !strings.Contains(err.Error(), "--profile") {
		t.Errorf("switch without a profile: %v", err)
	}
}

func TestSwitchStopsAtTheFailingStep(t *testing.T) {
	switchFixture(t, clientOf("desktop", bitwingconfig.BackupConfig{DownloadCommand: "fetch {}"}))
	steps := recordSteps(t, "backup pull")

	_, err := runCLI(t, switchCmd(), "--profile", "local")
	if err == nil || !strings.Contains(err.Error(), "bitwing backup pull failed") {
		t.Fatalf("err = %v", err)
	}
	if want := "serve stop|backup pull"; strings.Join(*steps, "|") != want {
		t.Errorf("steps = %v, want %s", *steps, want)
	}

	cfg, err := bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.RoutesAway() {
		t.Error("a failed pull cleared the routing, so a rerun would find nothing to do")
	}
	*steps = nil
	_, _ = runCLI(t, switchCmd(), "--profile", "local", "-o", "plain")
	if want := "serve stop|backup pull"; strings.Join(*steps, "|") != want {
		t.Errorf("rerun steps = %v, want %s", *steps, want)
	}
}

func TestSwitchToLocalOnAFreshMachinePulls(t *testing.T) {
	switchFixture(t, bitwingconfig.Config{Backup: bitwingconfig.BackupConfig{DownloadCommand: "fetch {}"}})
	writeLedger(t, filepath.Join(os.Getenv("HOME"), ".bitwing", "bitwing.db"), "")
	steps := recordSteps(t, "")

	out := mustRunCLI(t, switchCmd(), "--profile", "local", "-o", "json")
	var got switchReport
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Unchanged || strings.Join(*steps, "|") != "serve stop|backup pull|profile use local|serve start" {
		t.Errorf("fresh machine: report=%+v steps=%v", got, *steps)
	}
}

func TestProfileSetListRm(t *testing.T) {
	switchFixture(t, bitwingconfig.Config{})

	mustRunCLI(t, profileCmd(), "set", "--name", "desktop", "--url", "http://desktop:3201", "-o", "plain")
	if _, err := runCLI(t, profileCmd(), "set", "--name", "local", "--url", "http://desktop:3201"); err == nil {
		t.Error("local accepted a remote")
	}

	out := mustRunCLI(t, profileCmd(), "list", "-o", "json")
	rows := decodeNDJSON[profileRow](t, out)
	if len(rows) != 2 || rows[0].Name != "desktop" || rows[0].URL != "http://desktop:3201" || rows[0].Active || rows[1].Name != "local" || !rows[1].Active {
		t.Errorf("rows = %+v", rows)
	}

	cfg, err := bitwingconfig.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetCurrent("desktop"); err != nil {
		t.Fatal(err)
	}
	if err := bitwingconfig.Save(cfg); err != nil {
		t.Fatal(err)
	}
	out = mustRunCLI(t, profileCmd(), "list", "-o", "json")
	rows = decodeNDJSON[profileRow](t, out)
	if !rows[0].Active || rows[1].Active {
		t.Errorf("active after remote set = %+v", rows)
	}

	if out := mustRunCLI(t, profileCmd(), "rm", "--name", "desktop", "-o", "plain"); strings.TrimSpace(out) != "removed" {
		t.Errorf("rm = %q", out)
	}
	if out := mustRunCLI(t, profileCmd(), "rm", "--name", "desktop", "-o", "plain"); strings.TrimSpace(out) != "absent" {
		t.Errorf("second rm = %q", out)
	}
	if out := mustRunCLI(t, profileCmd(), "list", "-o", "plain"); strings.TrimSpace(out) != "local" {
		t.Errorf("list after rm = %q", out)
	}
}

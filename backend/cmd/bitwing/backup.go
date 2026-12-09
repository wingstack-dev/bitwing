package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/logger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

const backupInterval = 24 * time.Hour

// backupCheckInterval is how often the serve daemon asks whether a backup is
// due. Checking only every backupInterval let a check that ran seconds before
// the newest snapshot turned a day old skip it, which stretched the cadence to
// almost two days; DueForBackup still allows one snapshot per backupInterval.
const backupCheckInterval = time.Hour

func backupCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "backup",
		Short: "Snapshot and restore the central database",
		Long: `Everything bitwing tracks lives in one SQLite file, so a lost laptop is total
loss. Backup snapshots that file to ~/.bitwing/backups and restores from a
snapshot. The primary ledger uses ~/.bitwing/backups. A custom --db or
BITWING_DB file uses <resolved-database-path>.backups, with separate retention
and due checks. Symlink aliases select the same directory. Custom snapshots
stay local: the configured upload command and latest.db belong to the primary
ledger. Existing snapshots are never moved automatically.

Snapshots use SQLite's VACUUM INTO: they are consistent and safe to take while
the server is running. The serve daemon takes one daily while it runs.
Bitwing's repository declares a Sparkwing schedule named backup that runs
"bitwing backup run --due" hourly. Arm it on the ledger host if Sparkwing
should own backups:

  sparkwing schedules install -C <bitwing checkout> --schedule backup

If the ledger host runs the server too, run it with
"bitwing serve run --no-scheduled-backups" so only Sparkwing takes automatic
snapshots.

An optional upload command (configured, never hardcoded) ships each snapshot
offsite.

Configure retention and offsite upload in ~/.bitwing/config.yaml under "backup":
keep_count (snapshots to retain) and upload_command (run after each snapshot
with {} replaced by the snapshot path), e.g. "aws s3 cp {} s3://bucket/" or
"rclone copy {} remote:bitwing".

For continuous, point-in-time protection beyond daily snapshots, run Litestream
as a sidecar: it streams the SQLite WAL to S3 and restores to any moment.

Each upload also ships the same snapshot under the stable name latest.db, so
another machine fetches one known key with its download command and
"bitwing backup pull" installs it. Pull refuses to discard ticket work newer
than the snapshot unless --force says so.

Examples:
  bitwing backup run
  bitwing backup list
  bitwing backup restore -f ~/.bitwing/backups/bitwing-20260611T233500Z.db
  bitwing config set --backup-upload-command "aws s3 cp {} s3://my-bucket/bitwing/"
  bitwing config set --backup-download-command "aws s3 cp s3://my-bucket/bitwing/latest.db {}"
  bitwing backup pull`,
	}
	cmd.AddCommand(backupRunCmd(), backupListCmd(), backupRestoreCmd(), backupPullCmd())
	return cmd
}

// backupSkipped is what run --due emits when the newest snapshot is fresh enough.
type backupSkipped struct {
	Skipped bool   `json:"skipped"`
	Reason  string `json:"reason"`
}

func backupRunCmd() *cli.Command {
	var dbPath string
	var keep int
	var noUpload, due, release, force bool
	cmd := &cli.Command{
		Use:   "run",
		Short: "Take a snapshot now, prune old ones, and run the upload command",
		Long: `Take a snapshot, prune to the configured keep count, and run the upload
command when one is configured for the primary ledger. Custom --db and
BITWING_DB files use <resolved-database-path>.backups and skip that upload.
Use "backup list --db <path>" to inspect one database's snapshots.

--due snapshots only when the newest snapshot is at least a day old.
Skipping exits 0.

--release marks the ledger released (orphaned) by this machine before the
snapshot, so the snapshot itself tells the next machine it may take the
ledger. It refuses when another machine holds the ledger unless --force.

Without --release, a ledger nobody has marked yet becomes held by this
machine, and a ledger this machine has released or another machine holds is
still snapshotted locally but not uploaded: a stale copy must never replace
the holder's latest.db.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			cfg, _ := bitwingconfig.Load()
			if !cmd.Flags().Changed("keep") {
				keep = cfg.Backup.EffectiveKeepCount()
			}
			dir, err := backup.DirForDatabase(dbPath)
			if err != nil {
				return err
			}
			uploadReason := ""
			if release {
				if err := releaseLedger(cmd.Context(), dbPath, force); err != nil {
					return err
				}
			} else {
				reason, err := claimOrKeepHold(cmd.Context(), dbPath)
				if err != nil {
					return err
				}
				uploadReason = reason
			}
			if due {
				age, exists, err := backup.NewestSnapshotAge(dir, time.Now())
				if err != nil {
					return err
				}
				if !backup.ShouldBackupNow(age, exists, backupInterval) {
					skip := backupSkipped{Skipped: true, Reason: fmt.Sprintf("newest snapshot is %s old; due in %s",
						age.Round(time.Minute), (backupInterval - age).Round(time.Minute))}
					switch format {
					case cliout.JSON:
						return cliout.EmitJSON(cmd.OutOrStdout(), skip)
					case cliout.Plain:
						return nil
					default:
						fmt.Fprintf(cmd.OutOrStdout(), "%s skipped: %s\n", cli.Yellow("→"), skip.Reason)
						return nil
					}
				}
			}
			snap, err := backup.Run(cmd.Context(), dbPath, dir, keep)
			if err != nil {
				return err
			}

			if reason, err := customUploadReason(dbPath); err != nil {
				return err
			} else if reason != "" {
				uploadReason = reason
			}
			uploaded := false
			if !noUpload && cfg.Backup.UploadCommand != "" && uploadReason == "" {
				if err := uploadSnapshot(cmd.Context(), cfg.Backup.UploadCommand, snap.Path); err != nil {
					return fmt.Errorf("snapshot written to %s but upload failed: %w", snap.Path, err)
				}
				uploaded = true
			}

			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), backupRan{Snapshot: snap, Uploaded: uploaded, UploadSkipped: uploadReason})
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), snap.Path)
				return nil
			default:
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "%s snapshot %s (%s)\n", cli.Green("→"), snap.Name, humanSize(snap.Size))
				if uploaded {
					fmt.Fprintf(out, "%s uploaded via configured command\n", cli.Green("→"))
				}
				if uploadReason != "" {
					fmt.Fprintf(out, "%s not uploaded: %s\n", cli.Yellow("!"), uploadReason)
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&dbPath, "db", work.DBPath(), cli.Flag(cli.Optional, "Database to snapshot", "", "~/.bitwing/bitwing.db"))
	cmd.Flags().IntVar(&keep, "keep", bitwingconfig.DefaultBackupKeep, cli.Flag(cli.Optional, "Snapshots to retain after pruning", "", "from config"))
	cmd.Flags().BoolVar(&noUpload, "no-upload", false, cli.Flag(cli.Optional, "Skip the configured upload command", "", ""))
	cmd.Flags().BoolVar(&due, "due", false, cli.Flag(cli.Optional, "Snapshot only when the newest one is at least a day old", "", ""))
	cmd.Flags().BoolVar(&release, "release", false, cli.Flag(cli.Optional, "Mark the ledger released by this machine before snapshotting", "", ""))
	cmd.Flags().BoolVar(&force, "force", false, cli.Flag(cli.Optional, "Release a ledger another machine holds", "", ""))
	return cmd
}

// backupRan is the JSON shape of backup run; the snapshot keeps its old
// fields at the top level.
type backupRan struct {
	backup.Snapshot
	Uploaded      bool   `json:"uploaded"`
	UploadSkipped string `json:"upload_skipped,omitempty"`
}

// claimOrKeepHold makes an unmarked ledger this machine's and reports why a
// snapshot must stay local when the ledger is not held here.
func claimOrKeepHold(ctx context.Context, dbPath string) (skipUpload string, err error) {
	hold, err := backup.ReadHold(ctx, dbPath)
	if err != nil {
		return "", fmt.Errorf("read ledger hold: %w", err)
	}
	host := backup.HostName()
	switch {
	case hold.State == "":
		if _, statErr := os.Stat(dbPath); statErr != nil {
			return "", nil
		}
		return "", backup.WriteHold(ctx, dbPath, backup.Hold{State: backup.HoldHeld, Holder: host})
	case hold.HeldBy(host):
		return "", nil
	case hold.Released():
		return fmt.Sprintf("this machine released the ledger at %s; take it again with bitwing switch --profile local", hold.Since.UTC().Format(time.RFC3339)), nil
	default:
		return fmt.Sprintf("the ledger is held by %s since %s", hold.Holder, hold.Since.UTC().Format(time.RFC3339)), nil
	}
}

// releaseLedger marks the ledger released so the snapshot carries the
// permission to take it. Releasing another machine's hold is refused
// without force: that machine may still be writing.
func releaseLedger(ctx context.Context, dbPath string, force bool) error {
	hold, err := backup.ReadHold(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("read ledger hold: %w", err)
	}
	host := backup.HostName()
	if !hold.Released() && !hold.HeldBy(host) && !force {
		return fmt.Errorf("the ledger is held by %s since %s; release it there, or pass --force",
			hold.Holder, hold.Since.UTC().Format(time.RFC3339))
	}
	return backup.WriteHold(ctx, dbPath, backup.Hold{State: backup.HoldReleased, Holder: host})
}

func backupListCmd() *cli.Command {
	var dbPath string
	cmd := &cli.Command{
		Use:   "list",
		Short: "List snapshots, newest first",
		Args:  cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			dir, err := backup.DirForDatabase(dbPath)
			if err != nil {
				return err
			}
			snaps, err := backup.List(dir)
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), snaps)
			case cliout.Plain:
				for _, s := range snaps {
					fmt.Fprintln(cmd.OutOrStdout(), s.Path)
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				if len(snaps) == 0 {
					fmt.Fprintf(out, "no snapshots yet in %s; take one: bitwing backup run\n", dir)
					return nil
				}
				for _, s := range snaps {
					fmt.Fprintf(out, "%s  %s  %s\n", s.Name, humanSize(s.Size), ago(s.CreatedAt))
				}
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&dbPath, "db", work.DBPath(), cli.Flag(cli.Optional, "Database whose snapshots to list", "", "~/.bitwing/bitwing.db"))
	return cmd
}

func backupRestoreCmd() *cli.Command {
	var file, dbPath string
	cmd := &cli.Command{
		Use:   "restore",
		Short: "Replace the database with a snapshot (refuses while serve runs)",
		Long: `Restore overwrites the live database with a snapshot. It refuses while the
server is running, since a live process would hold the old file open and could
overwrite the restored data on shutdown. Stop it first: bitwing serve stop.

An existing destination symlink is preserved and its target is replaced.
Zero-byte snapshots are rejected before the destination or its sidecars change.
Nonempty snapshots must pass SQLite integrity checks; Bitwing-specific tables
are not required.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if file == "" {
				return fmt.Errorf("--file / -f is required\n  example: bitwing backup restore -f ~/.bitwing/backups/bitwing-20260611T233500Z.db")
			}
			if paths, err := resolveServePaths(); err == nil {
				if pid := readLivePID(paths.pid); pid != 0 {
					return fmt.Errorf("server is running (pid %d); stop it first: bitwing serve stop", pid)
				}
			}
			if err := backup.Restore(cmd.Context(), file, dbPath); err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), struct {
					Snapshot string `json:"snapshot"`
					Database string `json:"database"`
				}{file, dbPath})
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), dbPath)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s restored %s to %s\n", cli.Green("→"), file, dbPath)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", cli.Flag(cli.Required, "Snapshot file to restore (from backup list)", "", ""))
	cmd.Flags().StringVar(&dbPath, "db", work.DBPath(), cli.Flag(cli.Optional, "Database to restore into", "", "~/.bitwing/bitwing.db"))
	return cmd
}

type backupPulled struct {
	Snapshot string `json:"snapshot"`
	Database string `json:"database"`
	// Activity timestamps are RFC3339 or empty when a side had none.
	SnapshotActivity string `json:"snapshot_activity,omitempty"`
	LocalActivity    string `json:"local_activity,omitempty"`
	Forced           bool   `json:"forced,omitempty"`
	// Rescue holds the snapshot of the ledger a forced pull discarded.
	Rescue string `json:"rescue,omitempty"`
	// TakenFrom names the machine whose hold a forced pull overrode.
	TakenFrom string `json:"taken_from,omitempty"`
	// KeptLocal marks a pull that claimed the newer local ledger instead.
	KeptLocal bool `json:"kept_local,omitempty"`
}

func backupPullCmd() *cli.Command {
	var dbPath string
	var force, keepLocal bool
	cmd := &cli.Command{
		Use:   "pull",
		Short: "Fetch the newest offsite snapshot and restore it (refuses while serve runs)",
		Long: `Pull runs the configured download command to fetch latest.db, keeps the file
as a normal snapshot in the destination database's backup directory, and
restores it over that database. A custom --db is an explicit import of the
configured offsite ledger, with staging and rescue copies kept beside that
custom file. It refuses while the server is running, like restore.

Pull compares ledger activity before it installs anything: when this machine's
ledger holds a ticket, comment, group, finding, chore run, or other authored
write newer than the snapshot, the snapshot is kept but not installed, because
installing it would discard that work. Push this machine's ledger first
(bitwing backup run) or pass --force to discard it knowingly; a forced pull
snapshots the discarded ledger into its own backup directory first.

Pull also honors the ledger's hold: a snapshot taken while another machine
still held the ledger is refused, because that machine may still be writing.
Hand the ledger off there first (bitwing switch, or backup run --release),
or pass --force when it cannot. After restoring, this machine holds the
ledger.

--keep-local resolves the other refusal: when this machine's ledger is newer
than the snapshot and nobody holds the offsite one, it claims the local
ledger instead of installing the snapshot, which stays in its backup directory.

Examples:
  bitwing config set --backup-download-command "aws s3 cp s3://my-bucket/bitwing/latest.db {}"
  bitwing backup pull
  bitwing backup pull --force`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			if cfg.Backup.DownloadCommand == "" {
				return fmt.Errorf("no download command configured; set one with:\n" +
					"  bitwing config set --backup-download-command \"aws s3 cp s3://my-bucket/bitwing/latest.db {}\"")
			}
			if paths, err := resolveServePaths(); err == nil {
				if pid := readLivePID(paths.pid); pid != 0 {
					return fmt.Errorf("server is running (pid %d); stop it first: bitwing serve stop", pid)
				}
			}
			dir, err := backup.DirForDatabase(dbPath)
			if err != nil {
				return err
			}
			dest := backup.PullDest(dir, time.Now())
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create backups dir: %w", err)
			}
			if err := runDownload(cmd.Context(), cfg.Backup.DownloadCommand, dest); err != nil {
				return fmt.Errorf("pull: %w", err)
			}
			result, err := installPulled(cmd.Context(), dest, dbPath, dir, cfg.Backup.EffectiveKeepCount(), force, keepLocal)
			if err != nil {
				return err
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), result)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), dbPath)
			default:
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "%s pulled %s\n", cli.Green("→"), dest)
				if result.KeptLocal {
					fmt.Fprintf(out, "%s kept the newer local ledger and claimed it; the snapshot stays in backups\n", cli.Green("→"))
					return nil
				}
				fmt.Fprintf(out, "%s restored it to %s\n", cli.Green("→"), dbPath)
				if result.Forced {
					fmt.Fprintf(out, "%s discarded local activity from %s (snapshot activity %s); it is kept at %s\n",
						cli.Yellow("!"), result.LocalActivity, orNone(result.SnapshotActivity), result.Rescue)
				}
				if result.TakenFrom != "" {
					fmt.Fprintf(out, "%s took the ledger from %s, which had not released it\n", cli.Yellow("!"), result.TakenFrom)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dbPath, "db", work.DBPath(), cli.Flag(cli.Optional, "Database to restore into", "", "~/.bitwing/bitwing.db"))
	cmd.Flags().BoolVar(&force, "force", false, cli.Flag(cli.Optional, "Take the ledger even when another machine holds it, or over newer local activity", "", ""))
	cmd.Flags().BoolVar(&keepLocal, "keep-local", false, cli.Flag(cli.Optional, "Keep a newer local ledger and claim it, when nobody else holds the snapshot", "", ""))
	return cmd
}

// installPulled restores the snapshot unless it would discard newer local
// work; --force turns that refusal into a deliberate, snapshotted loss. The
// directory is pruned afterwards so pulls respect the keep count too.
func installPulled(ctx context.Context, snapshotPath, dbPath, dir string, keep int, force, keepLocal bool) (backupPulled, error) {
	local, err := backup.LatestActivity(ctx, dbPath)
	if err != nil {
		return backupPulled{}, fmt.Errorf("read local activity: %w", err)
	}
	remote, err := backup.LatestActivity(ctx, snapshotPath)
	if err != nil {
		return backupPulled{}, fmt.Errorf("read snapshot activity: %w", err)
	}
	result := backupPulled{Snapshot: snapshotPath, Database: dbPath}
	if local.Found {
		result.LocalActivity = local.At.UTC().Format(time.RFC3339)
	}
	if remote.Found {
		result.SnapshotActivity = remote.At.UTC().Format(time.RFC3339)
	}
	host := backup.HostName()
	hold, err := backup.ReadHold(ctx, snapshotPath)
	if err != nil {
		return backupPulled{}, fmt.Errorf("read snapshot hold: %w", err)
	}
	newerHere := local.Found && (!remote.Found || local.At.After(remote.At))
	if newerHere && keepLocal && !force {
		if !hold.Released() && !hold.HeldBy(host) {
			return backupPulled{}, fmt.Errorf("cannot keep the local ledger: %s holds the offsite one since %s; the snapshot is kept at %s",
				hold.Holder, hold.Since.UTC().Format(time.RFC3339), snapshotPath)
		}
		if err := backup.WriteHold(ctx, dbPath, backup.Hold{State: backup.HoldHeld, Holder: host}); err != nil {
			return backupPulled{}, fmt.Errorf("claim the local ledger: %w", err)
		}
		result.KeptLocal = true
		return result, nil
	}
	if newerHere && !force {
		return backupPulled{}, fmt.Errorf("local ledger has activity at %s newer than the snapshot (%s); "+
			"the snapshot is kept at %s\n  keep this ledger and claim it with: bitwing backup pull --keep-local\n  or discard it with: bitwing backup pull --force",
			result.LocalActivity, orNone(result.SnapshotActivity), snapshotPath)
	}
	if !hold.Released() && !hold.HeldBy(host) {
		if !force {
			return backupPulled{}, fmt.Errorf("the ledger is still held by %s since %s; the snapshot is kept at %s\n"+
				"  hand it off there first with: bitwing switch --profile <this machine>\n"+
				"  or take it anyway with: bitwing backup pull --force",
				hold.Holder, hold.Since.UTC().Format(time.RFC3339), snapshotPath)
		}
		result.TakenFrom = hold.Holder
	}
	result.Forced = newerHere
	if newerHere {
		rescue, err := backup.Run(ctx, dbPath, dir, 0)
		if err != nil {
			return backupPulled{}, fmt.Errorf("snapshot the ledger before discarding it: %w", err)
		}
		result.Rescue = rescue.Path
	}
	if err := backup.Restore(ctx, snapshotPath, dbPath); err != nil {
		return backupPulled{}, err
	}
	if err := backup.WriteHold(ctx, dbPath, backup.Hold{State: backup.HoldHeld, Holder: host}); err != nil {
		return backupPulled{}, fmt.Errorf("record this machine as the holder: %w", err)
	}
	if _, err := backup.Prune(dir, keep); err != nil {
		return result, err
	}
	return result, nil
}

func orNone(s string) string {
	if s == "" {
		return "no activity"
	}
	return s
}

// uploadSnapshot ships the snapshot twice: under its own name, and under the
// stable alias a puller fetches without listing the bucket. The alias is a
// hard link in a scratch directory so a name-based upload command keys it
// correctly without a second copy of the file.
func uploadSnapshot(ctx context.Context, command, snapshotPath string) error {
	if err := runPathCommand(ctx, command, snapshotPath); err != nil {
		return err
	}
	dir := filepath.Dir(snapshotPath)
	// safety: a kill mid-upload strands the previous scratch directory; sweep
	// before making another so they never pile up.
	if stale, _ := filepath.Glob(filepath.Join(dir, ".latest-*")); len(stale) > 0 {
		for _, d := range stale {
			_ = os.RemoveAll(d)
		}
	}
	scratch, err := os.MkdirTemp(dir, ".latest-*")
	if err != nil {
		return fmt.Errorf("stage %s: %w", backup.LatestAlias, err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	alias := filepath.Join(scratch, backup.LatestAlias)
	if err := os.Link(snapshotPath, alias); err != nil {
		if err := backup.CopyFile(snapshotPath, alias); err != nil {
			return fmt.Errorf("stage %s: %w", backup.LatestAlias, err)
		}
	}
	if err := runPathCommand(ctx, command, alias); err != nil {
		return fmt.Errorf("upload %s: %w", backup.LatestAlias, err)
	}
	return nil
}

// runDownload fetches the offsite alias through the configured download
// command into a partial file, proves a database arrived, and only then gives
// it the snapshot name at dest. A command that exits 0 without writing the
// file is reported, not trusted, and a failed download leaves nothing behind.
func runDownload(ctx context.Context, command, dest string) error {
	partial := dest + backup.PartialSuffix
	defer func() { _ = os.Remove(partial) }()
	if err := runPathCommand(ctx, command, partial); err != nil {
		return err
	}
	if _, err := os.Stat(partial); err != nil {
		return fmt.Errorf("download command exited 0 but wrote nothing to %s", partial)
	}
	if err := backup.Verify(ctx, partial); err != nil {
		return fmt.Errorf("downloaded file is not a bitwing database: %w", err)
	}
	return os.Rename(partial, dest)
}

func runPathCommand(ctx context.Context, command, path string) error {
	full := command + " " + shellQuote(path)
	if strings.Contains(command, "{}") {
		full = strings.ReplaceAll(command, "{}", shellQuote(path))
	}
	out, err := exec.CommandContext(ctx, "sh", "-c", full).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// startBackupTicker schedules off the age of the newest snapshot, not ticker uptime:
// the daemon reinstalls and restarts on every post-merge merge, which would reset an
// uptime ticker before it ever reached backupInterval. Failures are logged, never
// fatal: a backup problem must not take the server down.
func startBackupTicker(dbPath string) (stop func()) {
	done := make(chan struct{})
	ticker := time.NewTicker(backupCheckInterval)
	go func() {
		maybeScheduledBackup(dbPath)
		for {
			select {
			case <-done:
				ticker.Stop()
				return
			case <-ticker.C:
				maybeScheduledBackup(dbPath)
			}
		}
	}()
	return func() { close(done) }
}

// maybeScheduledBackup snapshots only when one is due: none exists yet, or the newest
// is at least backupInterval old.
func maybeScheduledBackup(dbPath string) {
	dir, err := backup.DirForDatabase(dbPath)
	if err != nil {
		logger.Error("scheduled backup", err, nil)
		return
	}
	due, err := backup.DueForBackup(dir, time.Now(), backupInterval)
	if err != nil {
		logger.Error("scheduled backup", err, nil)
		return
	}
	if !due {
		return
	}
	runScheduledBackup(dbPath, dir)
}

func customUploadReason(dbPath string) (string, error) {
	primary, err := backup.IsPrimaryDatabase(dbPath)
	if err != nil {
		return "", err
	}
	if !primary {
		return "custom database backups stay local; the configured upload belongs to the primary ledger", nil
	}
	return "", nil
}

func runScheduledBackup(dbPath, dir string) {
	cfg, _ := bitwingconfig.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	snap, err := backup.Run(ctx, dbPath, dir, cfg.Backup.EffectiveKeepCount())
	if err != nil {
		logger.Error("scheduled backup", err, nil)
		return
	}
	if cfg.Backup.UploadCommand != "" {
		reason, err := customUploadReason(dbPath)
		if err == nil && reason == "" {
			reason, err = claimOrKeepHold(ctx, dbPath)
		}
		switch {
		case err != nil:
			logger.Error("scheduled backup hold", err, nil)
		case reason != "":
			logger.Info("scheduled backup kept local", map[string]any{"snapshot": snap.Name, "reason": reason})
		default:
			if err := uploadSnapshot(ctx, cfg.Backup.UploadCommand, snap.Path); err != nil {
				logger.Error("scheduled backup upload", err, map[string]any{"snapshot": snap.Name})
			}
		}
	}
	logger.Info("scheduled backup", map[string]any{"snapshot": snap.Name, "bytes": snap.Size})
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

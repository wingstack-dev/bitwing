package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
)

func sourceDir() (string, error) {
	return env.SourceDir()
}

func gitOutput(dir string, args ...string) (string, error) {
	command := exec.Command("git", append([]string{"-C", dir}, args...)...)
	command.Env = env.CleanGitEnviron()
	out, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Mirrors Go's vcs.modified stamping (untracked included), so a binary built
// from this tree carries the dirty bit this returns.
func sourceTreeDirty(dir string) (bool, error) {
	out, err := gitOutput(dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

var (
	installOrdinaryUpdate = env.GoInstallBitwingAt
	installExactUpdate    = env.GoInstallBitwingToAt
)

func installUpdateCandidate(to, buildRepo, sourceRepo, target, binDir string) error {
	if to != "" {
		return installExactUpdate(buildRepo, sourceRepo, target, binDir)
	}
	return installOrdinaryUpdate(buildRepo, binDir)
}

func updateCmd() *cli.Command { return updateCmdWithTarget(readOnlyInstallTarget) }

func updateCmdWithTarget(probe func() updateTarget) *cli.Command {
	var check bool
	var noRestart bool
	var yes bool
	var pull bool
	var to, dir string
	cmd := &cli.Command{
		Use:   "update",
		Short: "Rebuild and reinstall bitwing from the local source checkout",
		Long: `Compares the installed binary's commit against the source checkout
(--dir, then $BITWING_SRC, then source_dir, then the enclosing Bitwing checkout) and reinstalls when they differ.

bitwing has no release tags: the binary knows only its build commit, so update
reasons about the commit range between the installed binary and the target
checkout. It reads the range, classifies each commit (feature / fix / breaking),
and gates a breaking change behind a [y/N] prompt before installing -- a
breaking update refuses to apply unattended (no TTY, no --yes).

  --check        compare local source only: exit 0 current/ahead, 1 update available,
                 2 unknown/diverged/errors; incompatible with action flags
  --to <commit>  install a specific commit instead of the checkout HEAD (may go
                 backward); it is built in a throwaway local checkout, so your
                 checkout and its HEAD are never modified
  --yes          proceed without the breaking-change prompt (for scripts)
  --pull         git fetch + fast-forward the checkout first (skipped if it
                 cannot fast-forward)
  --no-restart   leave a running serve daemon alone after reinstalling

Every other command prints a one-line stale-binary notice on stderr when this
binary is behind the checkout. It repeats at most once an hour per source
checkout, stamped in ~/.bitwing/notices, so a scripted loop is not flooded.

A binary built from a source tree with uncommitted or untracked changes is
stamped dirty by the Go toolchain, so it stays dirty until those changes are
committed. Only clean matching revisions are treated as current. Dirty builds/source
remain uncomparable by revision, including when both dirty flags match.

After a reinstall it restarts a running serve daemon so the daemon stops serving
the old in-memory code; if the restart cannot be done it warns loudly and names
"bitwing serve restart".`,
		Args: sourceSelectionArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if check {
				for _, flag := range []string{"pull", "to", "yes", "no-restart"} {
					if cmd.Flags().Changed(flag) {
						return fmt.Errorf("--check cannot be combined with --%s", flag)
					}
				}
				report := localTargetCheck(cmd.Context(), selectedVersionSource(dir), probe())
				if err := emitUpdateCheck(cmd.OutOrStdout(), format, report); err != nil {
					return err
				}
				if report.Status != "current" && report.Status != "ahead" {
					return updateCheckError{status: report.Status}
				}
				return nil
			}
			src := dir
			if src == "" {
				src, err = sourceDir()
				if err != nil {
					return err
				}
			}
			src, err = filepath.Abs(src)
			if err != nil {
				return err
			}
			errOut := cmd.ErrOrStderr()
			if pull {
				pullFastForward(errOut, src)
			}
			_, err = sourceTreeDirty(src)
			if err != nil {
				return err
			}

			targetRef := "HEAD"
			if to != "" {
				targetRef = to
			}
			target, err := gitOutput(src, "rev-parse", targetRef)
			if err != nil {
				return fmt.Errorf("cannot resolve %q in %s: %w", targetRef, src, err)
			}

			installedPath, err := env.InstalledBitwingPath(src)
			if err != nil {
				return err
			}
			before, _ := buildIdentityOnDisk(installedPath)
			comparison := localVersionCheck(cmd.Context(), src, versionReport{VCSRevision: before.Revision, Dirty: before.Dirty == nil || *before.Dirty, Binary: installedPath})
			upToDate := to == "" && comparison.Status == "current"
			outcome := "current"
			serveRestart := ""
			emit := func() error {
				after, reason := buildIdentityOnDisk(installedPath)
				status := outcome
				receipt := updateReceipt{Kind: "update", Tool: "bitwing", Target: "cli", Strategy: "source", Status: status, Before: before, After: after, Reason: reason, ServeRestart: serveRestart}
				switch format {
				case cliout.JSON:
					return json.NewEncoder(cmd.OutOrStdout()).Encode(receipt)
				case cliout.Plain:
					fmt.Fprintln(cmd.OutOrStdout(), primaryBuildIdentity(after))
					return nil
				default:
					fmt.Fprintf(cmd.OutOrStdout(), "Bitwing update: %s\n  Before  %s\n  After   %s\n  Binary  %s\n", status, identityLabel(before), identityLabel(after), installedPath)
					if reason != "" {
						fmt.Fprintln(cmd.OutOrStdout(), "  Reason "+reason)
					}
					return nil
				}
			}

			if upToDate {
				return emit()
			}

			beforeDirty := before.Dirty == nil || *before.Dirty
			proceed, err := reviewRange(errOut, src, before.Revision, target, beforeDirty, yes)
			if err != nil {
				return err
			}
			if !proceed {
				fmt.Fprintln(errOut, "bitwing: update declined")
				outcome = "declined"
				return emit()
			}

			// safety: a throwaway checkout leaves the user's HEAD and live frontend
			// bundle untouched until the candidate has validated.
			buildRepo := src
			if to != "" {
				wt, cleanup, werr := addBuildCheckout(src, target)
				if werr != nil {
					return werr
				}
				defer cleanup()
				buildRepo = wt
				fmt.Fprintf(errOut, "bitwing: building %s in a temporary checkout (source unchanged)\n", shortRev(target))
			}

			if err := installUpdateCandidate(to, buildRepo, src, target, filepath.Dir(installedPath)); err != nil {
				if to != "" {
					return fmt.Errorf("install candidate: %w", err)
				}
				return fmt.Errorf("go install: %w", err)
			}
			outcome = "updated"

			topUpConfig(errOut, src)

			// safety: the daemon runs the old code in memory until restarted; its
			// output goes to stderr so it never corrupts `-o json`.
			serveRestart = string(restartServeAfterUpdate(errOut, pidfileServeController{}, noRestart, target))

			return emit()
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", cli.Flag(cli.Optional, "Local source checkout", "", "BITWING_SRC, source_dir, or the enclosing checkout"))
	cmd.Flags().BoolVar(&check, "check", false, cli.Flag(cli.Optional, "Read-only local source check (0 current/ahead, 1 available, 2 unknown/error)", "", ""))
	cmd.Flags().BoolVar(&noRestart, "no-restart", false, cli.Flag(cli.Optional, "Do not restart a running serve daemon after reinstalling (for scripts that manage it)", "", ""))
	cmd.Flags().StringVar(&to, "to", "", cli.Flag(cli.Optional, "Install a specific commit (may go backward); built in a throwaway local checkout", "", "checkout HEAD"))
	cmd.Flags().BoolVar(&yes, "yes", false, cli.Flag(cli.Optional, "Proceed without the breaking-change prompt (for scripts)", "", ""))
	cmd.Flags().BoolVar(&pull, "pull", false, cli.Flag(cli.Optional, "git fetch + fast-forward the checkout before installing", "", ""))
	return cmd
}

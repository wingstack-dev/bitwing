package main

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/sandboxproxy"
)

// gitSyncMainCmd reconciles a shared checkout's local default branch against
// origin, which the raw-git guard leaves no other route for. It fast-forwards
// only when local is strictly behind, and refuses when local carries un-pushed
// commits, so it never silently drops work.
func gitSyncMainCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "sync-main",
		Short: "Fast-forward local main to origin when it is safely behind",
		Long: `Reconcile the local default branch (main/master) against its origin
counterpart. Fetches origin, then:

  - fast-forwards local main to origin/main when local is strictly behind
    (the common case after an out-of-band push to origin) -- no human needed;
  - reports and exits 0 when local main already matches origin;
  - refuses and exits nonzero when local main carries un-pushed commits
    (ahead or diverged), pointing at the escalation path rather than dropping
    work.

It never force-updates or discards un-pushed commits. Use -C to target another
checkout.

Examples:
  bitwing tools git sync-main
  bitwing tools git -C ../example-repo sync-main`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			rootCmd := exec.Command("git", "rev-parse", "--show-toplevel")
			if gitRepoDir != "" {
				rootCmd.Dir = gitRepoDir
			}
			rootBytes, err := rootCmd.Output()
			if err != nil {
				if gitRepoDir != "" {
					return fmt.Errorf("not in a git repo: %s", gitRepoDir)
				}
				return fmt.Errorf("not in a git repo")
			}
			gitRoot := strings.TrimSpace(string(rootBytes))
			gitCmd := func(a ...string) *exec.Cmd {
				c := exec.Command("git", a...)
				c.Dir = gitRoot
				return c
			}
			var result bytes.Buffer
			if err := syncMain(gitCmd, &result); err != nil {
				return err
			}
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if format == cliout.Pretty {
				_, err := io.Copy(cmd.OutOrStdout(), &result)
				return err
			}
			branch := resolveDefaultBranch(gitCmd)
			head, err := gitCmd("rev-parse", "refs/heads/"+branch).Output()
			if err != nil {
				return err
			}
			return cliout.Record(cmd, map[string]any{"branch": branch, "commit": strings.TrimSpace(string(head))}, strings.TrimSpace(string(head)))
		},
	}
	return cmd
}

// syncMain fast-forwards only when local is strictly behind; gitCmd runs git in
// the target repo, honoring the -C/--chdir group flag.
func syncMain(gitCmd func(...string) *exec.Cmd, w io.Writer) error {
	branch := resolveDefaultBranch(gitCmd)

	if gitCmd("show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run() != nil {
		return fmt.Errorf("no local %q branch to reconcile", branch)
	}

	out, err := gitCmd("fetch", "origin", branch).CombinedOutput()
	if err != nil {
		wrapped := fmt.Errorf("fetch origin %s: %w\n%s", branch, err, strings.TrimSpace(string(out)))
		return sandboxproxy.Explain(wrapped, string(out))
	}

	originRef := "refs/remotes/origin/" + branch
	if gitCmd("show-ref", "--verify", "--quiet", originRef).Run() != nil {
		return fmt.Errorf("no origin/%s to reconcile against", branch)
	}

	ahead, behind, err := aheadBehind(gitCmd, "refs/heads/"+branch, originRef)
	if err != nil {
		return err
	}

	if ahead > 0 {
		return fmt.Errorf(
			"refusing to reconcile %s: local is ahead %d / behind %d of origin -- it carries un-pushed commits.\n"+
				"sync-main only fast-forwards a behind-only branch; it will not drop local work.\n"+
				"if the local commits are stale, raise it for a human: bitwing ticket escalation raise",
			branch, ahead, behind,
		)
	}

	if behind == 0 {
		fmt.Fprintf(w, "%s %s already matches origin (0/0)\n", cli.Green("→"), branch)
		return nil
	}

	originSHA, err := gitCmd("rev-parse", originRef).Output()
	if err != nil {
		return fmt.Errorf("resolve origin/%s: %w", branch, err)
	}
	sha := strings.TrimSpace(string(originSHA))

	if currentBranch(gitCmd) == branch {
		if out, err := gitCmd("merge", "--ff-only", sha).CombinedOutput(); err != nil {
			return fmt.Errorf("fast-forward %s: %w\n%s", branch, err, strings.TrimSpace(string(out)))
		}
	} else {
		if out, err := gitCmd("update-ref", "refs/heads/"+branch, sha).CombinedOutput(); err != nil {
			return fmt.Errorf("fast-forward %s: %w\n%s", branch, err, strings.TrimSpace(string(out)))
		}
	}

	fmt.Fprintf(w, "%s fast-forwarded %s %d commit(s) to %s\n", cli.Green("→"), branch, behind, shortSHA(sha))
	return nil
}

func resolveDefaultBranch(gitCmd func(...string) *exec.Cmd) string {
	if out, err := gitCmd("symbolic-ref", "refs/remotes/origin/HEAD").Output(); err == nil {
		parts := strings.Split(strings.TrimSpace(string(out)), "/")
		if name := parts[len(parts)-1]; name != "" {
			return name
		}
	}
	for _, name := range []string{"main", "master"} {
		if gitCmd("show-ref", "--verify", "--quiet", "refs/heads/"+name).Run() == nil {
			return name
		}
	}
	return "main"
}

func aheadBehind(gitCmd func(...string) *exec.Cmd, local, upstream string) (ahead, behind int, err error) {
	out, err := gitCmd("rev-list", "--left-right", "--count", local+"..."+upstream).Output()
	if err != nil {
		return 0, 0, fmt.Errorf("compare %s against %s: %w", local, upstream, err)
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 2 {
		return 0, 0, fmt.Errorf("unexpected rev-list output %q", strings.TrimSpace(string(out)))
	}
	ahead, err = strconv.Atoi(fields[0])
	if err != nil {
		return 0, 0, fmt.Errorf("parse ahead count %q: %w", fields[0], err)
	}
	behind, err = strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parse behind count %q: %w", fields[1], err)
	}
	return ahead, behind, nil
}

func currentBranch(gitCmd func(...string) *exec.Cmd) string {
	out, err := gitCmd("rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	b := strings.TrimSpace(string(out))
	if b == "HEAD" {
		return ""
	}
	return b
}

func shortSHA(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

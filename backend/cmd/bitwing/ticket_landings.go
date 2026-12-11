package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func ticketRecordLandingsCmd() *cli.Command {
	var repo, ref, since string
	cmd := &cli.Command{
		Use:   "record-landings",
		Short: "Record commits that landed on a branch as evidence on the tickets they name",
		Long: `Read the commits on a repository's branch and record each one as evidence on
every ticket its subject line or Tickets trailer names. A ticket in triage moves
to in_flight. Done and cancelled tickets are skipped, and nothing is ever closed.

Bitwing remembers per repository how far it has read, so the next run starts
after the last commit it saw. Running it again records nothing twice. The first
run reads the branch's whole history, as does a run whose remembered commit this
checkout lacks; --since starts after a given commit instead, ignoring what was
remembered.

The repository is named after its checkout directory (the one holding .git),
and every worktree of it shares that name.

Examples:
  bitwing ticket record-landings --repo ~/code/bitwing
  bitwing ticket record-landings --repo . --ref main
  bitwing ticket record-landings --repo . --since v1.4.0 -o json`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if strings.TrimSpace(repo) == "" {
				return fmt.Errorf("--repo is required\n  example: bitwing ticket record-landings --repo ~/code/bitwing")
			}
			ctx := cmd.Context()
			name, err := landingRepositoryName(ctx, repo)
			if err != nil {
				return err
			}
			tip, err := resolveCommit(ctx, repo, ref)
			if err != nil {
				return fmt.Errorf("--ref %s: %w", ref, err)
			}
			l, err := openLedger(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			cursor, err := l.LandingCursor(ctx, ledger.LandingCursorRequest{Repository: name})
			if err != nil {
				return err
			}
			var resolvedCursor string
			if cursor.Commit != "" {
				resolvedCursor, _ = resolveCommit(ctx, repo, cursor.Commit)
			}
			alreadyRead := resolvedCursor != "" && isAncestor(ctx, repo, tip, resolvedCursor)
			var start string
			if since != "" {
				if start, err = resolveCommit(ctx, repo, since); err != nil {
					return fmt.Errorf("--since %s: %w", since, err)
				}
			} else if cursor.Commit != "" {
				if resolvedCursor != "" {
					start = resolvedCursor
				} else {
					fmt.Fprintf(cmd.ErrOrStderr(), "%s was last read through %s, which this checkout lacks; reading the whole branch\n", name, shortCommit(cursor.Commit))
				}
			}
			var commits []ledger.LandedCommit
			var recorded ledger.RecordLandingsResponse
			if since != "" || !alreadyRead {
				commits, err = landedCommits(ctx, repo, start, tip)
				if err != nil {
					return err
				}
				nextTip := tip
				if alreadyRead {
					nextTip = ""
				}
				expected := cursor.Commit
				recorded, err = l.RecordLandings(ctx, ledger.RecordLandingsRequest{
					Repository: name, Tip: nextTip, ExpectedCursor: &expected, Commits: commits, Actor: commandActor(cmd),
				})
				if err != nil {
					return err
				}
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitNDJSON(cmd.OutOrStdout(), recorded.Results)
			case cliout.Plain:
				for _, r := range recorded.Results {
					if r.Outcome == work.LandingRecorded {
						fmt.Fprintln(cmd.OutOrStdout(), r.Ticket)
					}
				}
				return nil
			}
			out := cmd.OutOrStdout()
			count := 0
			for _, r := range recorded.Results {
				line := fmt.Sprintf("%s %s %s", r.Ticket, shortCommit(r.Commit), r.Subject)
				switch r.Outcome {
				case work.LandingRecorded:
					count++
					if r.MovedTo != "" {
						line += " (moved to " + r.MovedTo + ")"
					}
					fmt.Fprintf(out, "%s %s\n", cli.Green("recorded"), line)
				case work.LandingSkipped:
					fmt.Fprintf(out, "skipped  %s (%s)\n", line, r.Reason)
				}
			}
			fmt.Fprintf(out, "%s read through %s: %d recorded from %d commits naming tickets\n", name, shortCommit(tip), count, len(commits))
			return nil
		},
	}
	cmd.Flags().StringVar(&repo, "repo", "", cli.Flag(cli.Required, "Path to the repository checkout to read", "", ""))
	cmd.Flags().StringVar(&ref, "ref", "origin/main", cli.Flag(cli.Optional, "Branch or commit whose landed commits are read", "", "origin/main"))
	cmd.Flags().StringVar(&since, "since", "", cli.Flag(cli.Optional, "Start after this commit instead of where the last run stopped", "", ""))
	addAuthorFlag(cmd)
	return cmd
}

// landingRepositoryName names a repository after the directory holding its
// common git directory, so every worktree of one repository shares a name.
func landingRepositoryName(ctx context.Context, repo string) (string, error) {
	out, err := landingGit(ctx, repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("--repo %s is not a git repository: %w", repo, err)
	}
	common := filepath.Clean(out)
	if filepath.Base(common) == ".git" {
		return filepath.Base(filepath.Dir(common)), nil
	}
	return strings.TrimSuffix(filepath.Base(common), ".git"), nil
}

func resolveCommit(ctx context.Context, repo, rev string) (string, error) {
	hash, err := landingGit(ctx, repo, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", errors.New("no such commit in this checkout")
	}
	return hash, nil
}

func isAncestor(ctx context.Context, repo, older, newer string) bool {
	if older == newer {
		return true
	}
	_, err := landingGit(ctx, repo, "merge-base", "--is-ancestor", older, newer)
	return err == nil
}

// landedCommits lists the commits after start up to tip, oldest first, that
// name at least one ticket in their subject or Tickets trailer. Keys mentioned
// only in a message body are references, not deliveries, and are ignored.
func landedCommits(ctx context.Context, repo, start, tip string) ([]ledger.LandedCommit, error) {
	if start == tip {
		return nil, nil
	}
	rng := tip
	if start != "" {
		rng = start + ".." + tip
	}
	out, err := landingGit(ctx, repo, "log", "--reverse",
		"--format=%H%x1f%s%x1f%(trailers:key=Tickets,valueonly,separator=%x2C)%x1e", rng)
	if err != nil {
		return nil, fmt.Errorf("read commits %s: %w", rng, err)
	}
	keyRE := regexp.MustCompile(`\b` + regexp.QuoteMeta(work.ActiveKeyPrefix()) + `-[1-9][0-9]*\b`)
	var commits []ledger.LandedCommit
	for _, rec := range strings.Split(out, "\x1e") {
		fields := strings.SplitN(strings.TrimSpace(rec), "\x1f", 3)
		if len(fields) < 3 {
			continue
		}
		seen := map[string]bool{}
		var keys []string
		for _, key := range keyRE.FindAllString(fields[1]+" "+fields[2], -1) {
			if seen[key] {
				continue
			}
			if _, err := work.ParseTicketKey(key); err != nil {
				continue
			}
			seen[key] = true
			keys = append(keys, key)
		}
		if len(keys) > 0 {
			commits = append(commits, ledger.LandedCommit{Commit: fields[0], Subject: fields[1], Tickets: keys})
		}
	}
	return commits, nil
}

func landingGit(ctx context.Context, repo string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
	c.Env = env.CleanGitEnviron()
	out, err := c.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func shortCommit(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

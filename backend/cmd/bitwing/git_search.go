package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

func gitSearchDiffsCmd() *cli.Command {
	o := &gitSearchCommon{}
	var query string
	cmd := &cli.Command{
		Use:   "search-diffs",
		Short: "When was a string added or removed? Shows diff hunks.",
		Long: `Find commits where a string was added or removed, and show the actual diff.

Examples:
  bitwing tools git search-diffs -q "oldFunction" -o plain
  bitwing tools git search-diffs -q "handleAuth" --author ledger-owner -n 5 -o plain`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if query == "" {
				return fmt.Errorf("--query / -q is required\n  example: bitwing tools git search-diffs -q \"oldFunction\"")
			}
			gitArgs := []string{"log", fmt.Sprintf("-S%s", query), "-p", "--format=%n%C(yellow)%h%C(reset) %C(cyan)%ad%C(reset) %an: %s", "--date=short", "--color=never"}
			gitArgs = append(gitArgs, o.args()...)

			out, err := runGitRaw(gitArgs...)
			if err != nil {
				return err
			}
			if out == "" {
				fmt.Fprintf(os.Stderr, "%s no commits found where %q was added or removed\n", cli.Yellow("→"), query)
				return nil
			}
			fmt.Fprintf(os.Stderr, "%s commits where %q was added/removed:\n", cli.Cyan("→"), query)
			return writeGitText(cmd, out)
		},
	}
	o.addFlags(cmd)
	cmd.Flags().StringVarP(&query, "query", "q", "", cli.Flag(cli.Required, "String to find in added or removed lines", "", ""))
	return cmd
}

func gitSearchMessagesCmd() *cli.Command {
	o := &gitSearchCommon{}
	var query string
	cmd := &cli.Command{
		Use:   "search-messages",
		Short: "Search commit messages",
		Long: `Find commits whose message contains the query. Shows full commit message.

Examples:
  bitwing tools git search-messages -q "fix auth" -o plain
  bitwing tools git search-messages -q "refactor" -n 10 -o plain`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if query == "" {
				return fmt.Errorf("--query / -q is required\n  example: bitwing tools git search-messages -q \"fix auth\"")
			}
			gitArgs := []string{"log", fmt.Sprintf("--grep=%s", query), "-i", "--format=%C(yellow)%h%C(reset) %C(cyan)%ad%C(reset) %an%n%n  %s%n  %b", "--date=short", "--color=never"}
			gitArgs = append(gitArgs, o.args()...)

			out, err := runGitRaw(gitArgs...)
			if err != nil {
				return err
			}
			if out == "" {
				fmt.Fprintf(os.Stderr, "%s no commits matching %q\n", cli.Yellow("→"), query)
				return nil
			}
			fmt.Fprintf(os.Stderr, "%s commits matching %q:\n", cli.Cyan("→"), query)
			return writeGitText(cmd, out)
		},
	}
	o.addFlags(cmd)
	cmd.Flags().StringVarP(&query, "query", "q", "", cli.Flag(cli.Required, "Text to find in commit messages", "", ""))
	return cmd
}

func gitSearchHistoryCmd() *cli.Command {
	o := &gitSearchCommon{}
	var file string
	cmd := &cli.Command{
		Use:   "search-history",
		Short: "Show commits that touched a file",
		Long: `Show all commits that modified a specific file, with diffs.

Examples:
  bitwing tools git search-history -f internal/server/hub.go -o plain
  bitwing tools git search-history -f hub.go -n 5 -o plain`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if file == "" {
				return fmt.Errorf("--file / -f is required\n  example: bitwing tools git search-history -f hub.go")
			}
			gitArgs := []string{"log", "-p", "--follow", "--format=%n%C(yellow)%h%C(reset) %C(cyan)%ad%C(reset) %an: %s", "--date=short", "--color=never"}
			gitArgs = append(gitArgs, o.args()...)
			gitArgs = append(gitArgs, "--", file)

			out, err := runGitRaw(gitArgs...)
			if err != nil {
				return err
			}
			if out == "" {
				fmt.Fprintf(os.Stderr, "%s no commits found for %s\n", cli.Yellow("→"), file)
				return nil
			}
			fmt.Fprintf(os.Stderr, "%s commits touching %s:\n", cli.Cyan("→"), file)
			return writeGitText(cmd, out)
		},
	}
	o.addFlags(cmd)
	cmd.Flags().StringVarP(&file, "file", "f", "", cli.Flag(cli.Required, "File path to trace", "", ""))
	return cmd
}

func gitSearchBlameCmd() *cli.Command {
	var file, query string
	cmd := &cli.Command{
		Use:   "search-blame",
		Short: "Show who changed each line, optionally filtered by query",
		Long: `Annotate a file showing who last changed each line.
If a query is given, only lines matching it are shown.

Examples:
  bitwing tools git search-blame -f internal/server/hub.go -o plain
  bitwing tools git search-blame -f hub.go -q "handleConnect" -o plain`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if file == "" {
				return fmt.Errorf("--file / -f is required\n  example: bitwing tools git search-blame -f hub.go")
			}
			out, err := runGitRaw("-c", "color.ui=false", "blame", "--", file)
			if err != nil {
				return fmt.Errorf("blame %s: %w", file, err)
			}

			if query != "" {
				q := strings.ToLower(query)
				var filtered []string
				for _, line := range strings.Split(out, "\n") {
					if strings.Contains(strings.ToLower(line), q) {
						filtered = append(filtered, line)
					}
				}
				if len(filtered) == 0 {
					fmt.Fprintf(os.Stderr, "%s no lines matching %q in %s\n", cli.Yellow("→"), query, file)
					return nil
				}
				fmt.Fprintf(os.Stderr, "%s %d lines matching %q in %s:\n\n", cli.Cyan("→"), len(filtered), query, file)
				return writeGitText(cmd, strings.Join(filtered, "\n"))
			}
			return writeGitText(cmd, out)
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", cli.Flag(cli.Required, "File to annotate", "", ""))
	cmd.Flags().StringVarP(&query, "query", "q", "", cli.Flag(cli.Optional, "Only show lines containing this text", "", ""))
	return cmd
}

func gitSearchShowCmd() *cli.Command {
	o := &showOptions{}
	var file string
	cmd := &cli.Command{
		Use:   "search-show",
		Short: "Show a file at a point in history",
		Long: `Display the contents of a file at a specific commit, tag, branch, or date.

Examples:
  bitwing tools git search-show -f internal/server/hub.go -o plain
  bitwing tools git search-show -f hub.go --at HEAD~10 -o plain
  bitwing tools git search-show -f hub.go --at 2025-06-01 -o plain
  bitwing tools git search-show -f hub.go --at v1.0.0 -o plain`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if file == "" {
				return fmt.Errorf("--file / -f is required\n  example: bitwing tools git search-show -f hub.go --at v1.0.0")
			}
			ref := o.at
			if ref == "" {
				ref = "HEAD"
			}

			if len(ref) >= 8 && (ref[4] == '-' || ref[2] == '/') {
				commitOut, err := runGitRaw("log", "-1", "--format=%H", "--before="+ref)
				if err != nil || strings.TrimSpace(commitOut) == "" {
					return fmt.Errorf("no commits found before %s", ref)
				}
				ref = strings.TrimSpace(commitOut)
			}

			out, err := runGitRaw("show", ref+":"+file)
			if err != nil {
				return fmt.Errorf("show %s at %s: %w", file, ref, err)
			}
			fmt.Fprintf(os.Stderr, "%s %s at %s:\n\n", cli.Cyan("→"), file, ref)
			return writeGitText(cmd, out)
		},
	}
	cmd.Flags().StringVarP(&file, "file", "f", "", cli.Flag(cli.Required, "File to show", "", ""))
	cmd.Flags().StringVar(&o.at, "at", "", "Commit, branch, tag, or date (default: HEAD)")
	return cmd
}

type showOptions struct {
	at string
}

type gitSearchCommon struct {
	limit  int
	author string
	since  string
	until  string
}

func (o *gitSearchCommon) addFlags(cmd *cli.Command) {
	cmd.Flags().IntVarP(&o.limit, "limit", "n", 10, "Max results")
	cmd.Flags().StringVar(&o.author, "author", "", "Filter by author")
	cmd.Flags().StringVar(&o.since, "since", "", "Commits after date (e.g. 2025-01-01)")
	cmd.Flags().StringVar(&o.until, "until", "", "Commits before date")
}

func (o *gitSearchCommon) args() []string {
	var a []string
	a = append(a, fmt.Sprintf("-%d", o.limit))
	if o.author != "" {
		a = append(a, "--author="+o.author)
	}
	if o.since != "" {
		a = append(a, "--since="+o.since)
	}
	if o.until != "" {
		a = append(a, "--until="+o.until)
	}
	return a
}

// runGitRaw returns raw output, preserving color codes, and honors the persistent
// -C/--chdir flag on the `bitwing git` group.
func runGitRaw(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "GIT_PAGER=cat")
	if gitRepoDir != "" {
		cmd.Dir = gitRepoDir
	}
	out, err := cmd.Output()
	if err != nil {
		exitErr := &exec.ExitError{}
		if errors.As(err, &exitErr) {
			stderr := strings.TrimSpace(string(exitErr.Stderr))
			if stderr != "" {
				return "", fmt.Errorf("git: %s", stderr)
			}
		}
		return "", fmt.Errorf("git: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func writeGitText(cmd *cli.Command, text string) error {
	format, err := cliout.Resolve(cmd)
	if err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	return cliout.WriteText(cmd.OutOrStdout(), format, "git", text+"\n")
}

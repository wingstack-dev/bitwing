package main

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

func gitBranchesCmd() *cli.Command {
	o := &branchesOptions{}
	cmd := &cli.Command{
		Use:   "branches",
		Short: "List branches with status, age, and ahead/behind",
		Long: `Show all branches with useful context: last commit date, author,
ahead/behind vs default branch, and merged status.

Examples:
  bitwing tools git branches
  bitwing tools git branches --all
  bitwing tools git branches --merged`,
		RunE: o.run,
	}
	cmd.Flags().BoolVarP(&o.all, "all", "a", false, "Include remote branches")
	cmd.Flags().BoolVar(&o.merged, "merged", false, "Only show merged branches")
	cmd.Flags().BoolVar(&o.noMerged, "no-merged", false, "Only show unmerged branches")
	return cmd
}

type branchesOptions struct {
	all      bool
	merged   bool
	noMerged bool
}

func (o *branchesOptions) run(cmd *cli.Command, args []string) error {
	format, err := cliout.Resolve(cmd)
	if err != nil {
		return err
	}
	gitRun := func(args ...string) *exec.Cmd {
		c := exec.Command("git", args...)
		if gitRepoDir != "" {
			c.Dir = gitRepoDir
		}
		return c
	}

	defaultBranch := "main"
	if out, err := gitRun("symbolic-ref", "refs/remotes/origin/HEAD").Output(); err == nil {
		parts := strings.Split(strings.TrimSpace(string(out)), "/")
		defaultBranch = parts[len(parts)-1]
	}

	currentOut, _ := gitRun("rev-parse", "--abbrev-ref", "HEAD").Output()
	current := strings.TrimSpace(string(currentOut))

	listArgs := []string{"branch", "--format=%(refname:short)\t%(committerdate:relative)\t%(authorname)\t%(objectname:short)"}
	if o.all {
		listArgs = append(listArgs, "-a")
	}
	if o.merged {
		listArgs = append(listArgs, "--merged")
	}
	if o.noMerged {
		listArgs = append(listArgs, "--no-merged")
	}

	out, err := gitRun(listArgs...).Output()
	if err != nil {
		return fmt.Errorf("git branch: %w", err)
	}

	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 || (len(lines) == 1 && lines[0] == "") {
		if format == cliout.Pretty {
			fmt.Fprintln(cmd.OutOrStdout(), "No branches found")
		}
		return nil
	}

	if format == cliout.Pretty {
		fmt.Fprintf(cmd.OutOrStdout(), "%d branches (default: %s)\n\n", len(lines), defaultBranch)
	}

	for _, line := range lines {
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 4 {
			continue
		}
		name, age, author, sha := parts[0], parts[1], parts[2], parts[3]

		if strings.Contains(name, "HEAD") {
			continue
		}

		aheadBehind := ""
		if name != defaultBranch && !strings.HasPrefix(name, "origin/") {
			abOut, err := gitRun("rev-list", "--left-right", "--count", defaultBranch+"..."+name).Output()
			if err == nil {
				abParts := strings.Fields(strings.TrimSpace(string(abOut)))
				if len(abParts) == 2 {
					behind, ahead := abParts[0], abParts[1]
					if behind != "0" || ahead != "0" {
						aheadBehind = fmt.Sprintf("+%s/-%s", ahead, behind)
					}
				}
			}
		}

		if format == cliout.JSON {
			if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"name": name, "age": age, "author": author, "commit": sha, "ahead_behind": aheadBehind, "current": name == current, "default": name == defaultBranch}); err != nil {
				return err
			}
			continue
		}
		if format == cliout.Plain {
			fmt.Fprintln(cmd.OutOrStdout(), name)
			continue
		}
		marker := "  "
		if name == current {
			marker = cli.Green("* ")
			name = cli.Green(name)
		}
		if name == defaultBranch || strings.HasSuffix(name, "/"+defaultBranch) {
			name = cli.Cyan(name)
		}

		line := fmt.Sprintf("%s%-30s %s  %-7s  %-15s  %s", marker, name, sha, aheadBehind, age, author)
		fmt.Fprintln(cmd.OutOrStdout(), line)
	}

	return nil
}

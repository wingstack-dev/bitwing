package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

func toolsCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "tools",
		Short: "Developer utilities",
	}
	cmd.AddCommand(gitCmd2(), riplaceCmd(), portsCmd(), activityCmd(), resolveCmd(), surfaceDumpCommand())
	return cmd
}

// resolveCmd provides an exit-code check for command discovery.
func resolveCmd() *cli.Command {
	var path string
	cmd := &cli.Command{
		Use:   "resolve",
		Short: "Check whether a command path resolves; exit nonzero if it does not",
		Long: `Resolve a space-separated command path against the bitwing command tree
and report whether it names a real command. Exits 0 when the path resolves
(printing its canonical form) and nonzero when it does not -- a clean
exit-code check for verifying that a command was removed or moved, without
grepping --help output.

Hidden commands resolve too, so an exec target that is off the help surface can
be verified. Aliases are accepted; the canonical path is always printed.

Examples:
  bitwing tools resolve --path "ticket status"      # exit 0, prints canonical path
  bitwing tools resolve --path "ticket oldsub"      # exit 1, unknown command
  bitwing tools resolve --path "tools surface"      # exit 0 (hidden but present)`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if strings.TrimSpace(path) == "" {
				return fmt.Errorf("--path is required\n  example: bitwing tools resolve --path \"ticket status\"")
			}
			tokens := strings.Fields(path)
			for _, t := range tokens {
				if strings.HasPrefix(t, "-") {
					return fmt.Errorf("--path takes command names only, not flags: got %q", t)
				}
			}

			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}

			surface := newRootCmd()
			found, rest, _ := surface.Find(tokens)
			if len(rest) > 0 || found == surface {
				stuck := found.CommandPath()
				unknown := tokens[0]
				if len(rest) > 0 {
					unknown = rest[0]
				}
				return fmt.Errorf("%q does not resolve: unknown command %q under %q", path, unknown, stuck)
			}

			canonical := found.CommandPath()
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{
					"path":     path,
					"resolved": true,
					"command":  canonical,
				})
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), canonical)
			default:
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", cli.Green("✓"), canonical)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "path", "",
		cli.Flag(cli.Required, "Command path to resolve (space-separated command names)", `"ticket status"`, ""))
	return cmd
}

// gitRepoDir is bound to the persistent -C / --chdir flag on the git command
// group; empty means the current working directory, like plain git.
var gitRepoDir string

func gitCmd2() *cli.Command {
	cmd := &cli.Command{
		Use:     "git",
		Short:   "Git utilities",
		Aliases: []string{"g"},
	}
	cmd.PersistentFlags().StringVarP(&gitRepoDir, "chdir", "C", "",
		"Run as if bitwing was started in this repo path (like `git -C <path>`)")
	cmd.AddCommand(
		gitCommitCmd(),
		expressCmd(),
		gitPushCmd(),
		gitSyncMainCmd(),
		gitBranchesCmd(),
		gitSearchDiffsCmd(),
		gitSearchMessagesCmd(),
		gitSearchHistoryCmd(),
		gitSearchBlameCmd(),
		gitSearchShowCmd(),
	)
	return cmd
}

type riplaceFile struct {
	Path    string `json:"path"`
	Matches int    `json:"matches"`
	Changed bool   `json:"changed"`
}

type riplaceOptions struct {
	search  string
	replace string
	glob    string
	typ     string
	dryRun  bool
	literal bool
}

func riplaceCmd() *cli.Command {
	o := &riplaceOptions{}
	cmd := &cli.Command{
		Use:   "riplace",
		Short: "Find and replace across files using ripgrep",
		Long: `Search for a pattern across files and replace all occurrences.
Uses ripgrep for fast file matching. Supports multiline patterns.

Runs across the whole git repository (honoring .gitignore) but only edits files
under your current directory, so the same set of files is searched no matter
which subdirectory you invoke it from. --glob and --type patterns are matched
from the repository root.

For multiline search, use \n in the search string:
  bitwing tools riplace -s "func old() {\n  return nil\n}" -r "func new() {\n  return 0\n}" -F

Or use regex with [\s\S] for cross-line matching:
  bitwing tools riplace -s "func old\(\)[\s\S]*?\}" -r "func new() { return 0 }"

Examples:
  bitwing tools riplace -s "oldFunc" -r "newFunc" --glob "*.go"
  bitwing tools riplace -s "old name" -r "new name" -F
  bitwing tools riplace -s "outdated" -r "current" --dry-run`,
		Args: cli.NoArgs,
		RunE: o.run,
	}
	cmd.Flags().StringVarP(&o.search, "search", "s", "",
		"Pattern to find (required)")
	cmd.Flags().StringVarP(&o.replace, "replace", "r", "",
		"Replacement text (required; may be empty only with --replace explicitly set)")
	cmd.Flags().StringVarP(&o.glob, "glob", "g", "",
		"Filter files by cwd-relative glob (e.g. \"*.go\", \"src/**/*.ts\"); absolute paths are rejected")
	cmd.Flags().StringVarP(&o.typ, "type", "t", "",
		"Filter by file type (e.g. \"go\", \"ts\", \"py\")")
	cmd.Flags().BoolVar(&o.dryRun, "dry-run", false,
		"Show what would change without modifying files")
	cmd.Flags().BoolVarP(&o.literal, "literal", "F", false,
		"Treat search as literal string, not regex")
	return cmd
}

func (o *riplaceOptions) run(cmd *cli.Command, _ []string) error {
	return o.execute(cmd, cmd.Flags().Changed("replace"))
}

func (o *riplaceOptions) execute(cmd *cli.Command, replaceSet bool) error {
	format, err := cliout.Resolve(cmd)
	if err != nil {
		return err
	}
	rows := []riplaceFile{}
	emit := func() error {
		if format == cliout.JSON {
			return cliout.EmitJSON(cmd.OutOrStdout(), struct {
				DryRun bool          `json:"dry_run"`
				Files  []riplaceFile `json:"files"`
			}{o.dryRun, rows})
		}
		for _, row := range rows {
			if format == cliout.Plain {
				fmt.Fprintln(cmd.OutOrStdout(), row.Path)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s (%d matches, changed: %t)\n", row.Path, row.Matches, row.Changed)
			}
		}
		return nil
	}
	if o.search == "" {
		return fmt.Errorf("--search / -s is required\n  example: bitwing tools riplace -s \"oldFunc\" -r \"newFunc\"")
	}
	if !replaceSet {
		return fmt.Errorf("--replace / -r is required\n  example: bitwing tools riplace -s \"oldFunc\" -r \"newFunc\"")
	}
	search := o.search
	replace := o.replace

	if _, err := exec.LookPath("rg"); err != nil {
		return fmt.Errorf("ripgrep (rg) not found -- install it: https://github.com/BurntSushi/ripgrep")
	}

	if o.glob != "" && filepath.IsAbs(o.glob) {
		cwd, _ := os.Getwd()
		return fmt.Errorf("--glob must be a cwd-relative pattern, not an absolute path (%q)\n"+
			"  globs match against files under the current directory: %s\n"+
			"  drop the leading path, or run riplace from a directory that contains the file", o.glob, cwd)
	}

	isMultiline := strings.Contains(search, "\n") || strings.Contains(search, `\n`) ||
		strings.Contains(search, `[\s\S]`) || strings.Contains(search, `(?s)`)

	searchForFile := search
	replaceForFile := replace
	if o.literal {
		searchForFile = unescapeLiteral(search)
		replaceForFile = unescapeLiteral(replace)
	}

	rgArgs := []string{"--files-with-matches", "--no-messages"}
	if o.literal {
		rgArgs = append(rgArgs, "--fixed-strings")
	}
	if isMultiline || o.literal {
		rgArgs = append(rgArgs, "--multiline")
	}
	if o.glob != "" {
		rgArgs = append(rgArgs, "--glob", o.glob)
	}
	if o.typ != "" {
		rgArgs = append(rgArgs, "--type", o.typ)
	}

	rgSearch := search
	if o.literal {
		rgSearch = searchForFile // hack: real newlines for rg --fixed-strings --multiline
	}
	rgArgs = append(rgArgs, rgSearch)

	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	cwd = realPath(cwd)

	// hack: rg mis-anchors a parent .gitignore pattern when its walk root is a
	// subdirectory, so anchor the walk at the git top-level and scope edits to
	// files under cwd to keep the blast radius unchanged.
	searchRoot := cwd
	scopeToCwd := false
	if root := gitTopLevel(cwd); root != "" && root != cwd {
		searchRoot = root
		scopeToCwd = true
	}

	rgCmd := exec.Command("rg", rgArgs...)
	rgCmd.Dir = searchRoot
	out, err := rgCmd.Output()
	if err != nil {
		exitErr := &exec.ExitError{}
		if errors.As(err, &exitErr) {
			if err := o.reportNoMatch(); err != nil {
				return err
			}
			if exitErr.ExitCode() == 1 {
				return emit()
			}
		}
		return fmt.Errorf("rg: %w", err)
	}

	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		f := line
		if !filepath.IsAbs(f) {
			f = filepath.Join(searchRoot, f)
		}
		if scopeToCwd && !underDir(f, cwd) {
			continue
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		if err := o.reportNoMatch(); err != nil {
			return err
		}
		return emit()
	}

	fileCounts := make(map[string]int)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		content := string(data)
		var count int
		if o.literal {
			count = strings.Count(content, searchForFile)
		} else {
			re, err := regexp.Compile("(?s)" + search)
			if err != nil {
				return fmt.Errorf("invalid regex %q: %w", search, err)
			}
			count = len(re.FindAllStringIndex(content, -1))
		}
		fileCounts[f] = count
	}

	if o.dryRun {
		for _, f := range files {
			rel, _ := filepath.Rel(cwd, f)
			rows = append(rows, riplaceFile{Path: rel, Matches: fileCounts[f]})
		}
		return emit()
	}

	var re *regexp.Regexp
	if !o.literal {
		re, err = regexp.Compile("(?s)" + search)
		if err != nil {
			return fmt.Errorf("invalid regex %q: %w", search, err)
		}
	}

	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("replace %s: %w", f, err)
		}

		content := string(data)
		var newContent string
		if o.literal {
			newContent = strings.ReplaceAll(content, searchForFile, replaceForFile)
		} else {
			newContent = re.ReplaceAllString(content, replace)
		}

		if content == newContent {
			continue
		}

		if err := os.WriteFile(f, []byte(newContent), 0o644); err != nil {
			return fmt.Errorf("replace %s: %w", f, err)
		}
		rel, _ := filepath.Rel(cwd, f)
		if rel == "" {
			rel = f
		}
		rows = append(rows, riplaceFile{Path: rel, Matches: fileCounts[f], Changed: true})
	}

	return emit()
}

// reportNoMatch fails loudly when an active glob or type filter itself selects
// nothing (a mistyped or wrong-scope filter), and is a benign no-op otherwise.
func (o *riplaceOptions) reportNoMatch() error {
	if o.glob != "" || o.typ != "" {
		selected, err := filterSelectsFiles(o.glob, o.typ)
		if err != nil {
			return err
		}
		if !selected {
			cwd, _ := os.Getwd()
			return fmt.Errorf("%s matched no files under %s -- nothing to search\n"+
				"  globs are cwd-relative; check the pattern or run from a directory that contains the target",
				describeFilter(o.glob, o.typ), cwd)
		}
	}
	return nil
}

// filterSelectsFiles reports whether rg's file listing selects at least one file
// under cwd. rg exits nonzero when the filter excludes everything.
func filterSelectsFiles(glob, typ string) (bool, error) {
	args := []string{"--files", "--no-messages"}
	if glob != "" {
		args = append(args, "--glob", glob)
	}
	if typ != "" {
		args = append(args, "--type", typ)
	}
	out, err := exec.Command("rg", args...).Output()
	if err != nil {
		exitErr := &exec.ExitError{}
		if errors.As(err, &exitErr) {
			return false, nil
		}
		return false, fmt.Errorf("rg --files: %w", err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func describeFilter(glob, typ string) string {
	switch {
	case glob != "" && typ != "":
		return fmt.Sprintf("glob %q with type %q", glob, typ)
	case glob != "":
		return fmt.Sprintf("glob %q", glob)
	default:
		return fmt.Sprintf("type %q", typ)
	}
}

// gitTopLevel returns the symlink-resolved working tree containing dir, or ""
// when dir is not inside a git repository.
func gitTopLevel(dir string) string {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return realPath(strings.TrimSpace(string(out)))
}

// realPath resolves symlinks so path comparisons are reliable (macOS
// /tmp -> /private/tmp, worktree links). Unresolvable input is returned as-is.
func realPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

func underDir(path, dir string) bool {
	if path == dir {
		return true
	}
	return strings.HasPrefix(path, dir+string(filepath.Separator))
}

func unescapeLiteral(s string) string {
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\t`, "\t")
	s = strings.ReplaceAll(s, `\r`, "\r")
	s = strings.ReplaceAll(s, `\\`, "\\")
	return s
}

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/app"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/config"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/logger"
	"github.com/wingstack-dev/bitwing/backend/internal/sandboxproxy"
	"github.com/wingstack-dev/bitwing/backend/internal/staleness"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func main() {
	root := newRootCmd()

	if err := root.Execute(); err != nil {
		if !updateCheckOutcome(err) {
			fmt.Fprintln(os.Stderr, cli.Red(err.Error()))
		}
		os.Exit(commandFailureCode(err, os.Args[1:]))
	}
	nudgeIfStale(topLevelCommand(root))
}

func topLevelCommand(root *cli.Command) string {
	target, _, err := root.Find(os.Args[1:])
	if err != nil || target == nil {
		return ""
	}
	for target.Parent() != nil && target.Parent() != root {
		target = target.Parent()
	}
	if target == root {
		return ""
	}
	return target.Name()
}

// nudgeStaleSkip lists commands that never print the nudge: they fix or report
// the version themselves, manage the daemon, or are sourced into every shell
// where a stray stderr line is noise.
var nudgeStaleSkip = map[string]bool{
	"":       true,
	"help":   true,
	"update": true, "version": true,
	"serve": true, "completion": true,
}

// nudgeIfStale warns when this binary is older than its source checkout, at most
// once an hour per checkout. Every failure is swallowed and the line goes to
// stderr, so the check can never disturb the command the user ran or corrupt its
// JSON on stdout. The throttle is read before the git calls, so a suppressed
// notice costs nothing.
func nudgeIfStale(cmd string) {
	if nudgeStaleSkip[cmd] {
		return
	}
	cfg, err := bitwingconfig.Load()
	if err != nil || cfg.SourceDir == "" {
		return
	}
	stateDir, err := bitwingconfig.StateDir()
	if err != nil {
		return
	}
	now := time.Now()
	if !staleness.NoticeDue(stateDir, cfg.SourceDir, now) {
		return
	}
	v := buildVersionReport()
	if msg := staleness.Check("bitwing", cfg.SourceDir, v.VCSRevision, v.Dirty); msg != "" {
		fmt.Fprintln(os.Stderr, msg)
		staleness.MarkNoticed(stateDir, cfg.SourceDir, now)
	}
}

// newRootCmd builds the whole command tree.
func newRootCmd() *cli.Command {
	root := &cli.Command{
		Use:   "bitwing",
		Short: "bitwing -- durable tickets, findings, groups, chores, and delivery decisions",
		PersistentPreRunE: func(cmd *cli.Command, _ []string) error {
			if cmd.Parent() != nil && cmd.Parent().Name() == "serve" && cmd.Name() != "run" {
				_, err := cliout.Resolve(cmd)
				return err
			}
			if cmd.Parent() != nil && cmd.Parent().Parent() == nil {
				if cmd.Name() == "version" {
					return nil
				}
				if cmd.Name() == "update" {
					check, _ := cmd.Flags().GetBool("check")
					if check {
						return nil
					}
				}
			}
			if err := bitwingconfig.MigrateRemovedState(); err != nil {
				return err
			}
			commandRoutes = ledgerCommandRoutes(cmd)
			if err := refuseLocalOnlyWhenRoutedAway(cmd); err != nil {
				return err
			}
			return nil
		},
	}

	root.AddCommand(initCmd(), serveCmd(), configCmd(), toolsCmd(), remoteCmd(), profileCmd(), switchCmd())
	root.AddCommand(infoCmd(), ticketCmd(), choreCmd(), workflowCmd(), deliveryProfileCmd(), groupCmd(), briefCmd(), docsCmd(),
		versionCmd(), updateCmd(), backupCmd())

	root.AddCommand(inboxCmd())

	root.AddCommand(findingCmd())

	root.AddCommand(completionCmd())

	cliout.Configure(root)
	return root
}

func gitCommitCmd() *cli.Command {
	o := &quickCommitOptions{}
	cmd := &cli.Command{
		Use:   "commit",
		Short: "Quick commit with validation (no LLM)",
		Long: fmt.Sprintf(`Stage and commit files with a validated conventional commit message.
No LLM call -- instant. Validates type, length, and format locally.

The subject is "type: description" or "type(scope): description" and may be at
most %d characters; a longer one is rejected before anything is staged, with the
length it measured.

Ticket and group trailers are resolved for you. Repeat --trailer key=value for
any others; they are appended after those, in the order given.

Staging through commit is serialized per worktree: a second invocation waits for
the first rather than riding along in its commit. A commit that committed
nothing fails, naming the commit each file it was given already matches.

Examples:
  bitwing tools git commit -s "fix: resolve race" -f file1.go
  bitwing tools git commit -s "feat: add auth" -w "Add JWT middleware" -W "API needs auth" -f file1.go -f file2.go
  bitwing tools git commit -a -s "chore: update deps"
  bitwing tools git commit -s "fix: ..." -f file.go --trailer "Co-Authored-By=Ada <ada@example.com>"
  bitwing tools git -C ../example-repo commit -s "fix: ..." -f file.go`, maxCommitSubject),
		Args: cli.NoArgs,
		RunE: o.run,
	}
	cmd.Flags().StringVarP(&o.subject, "subject", "s", "",
		cli.Flag(cli.Required, "Commit subject (type: description)", "", ""))
	cmd.Flags().StringVarP(&o.what, "what", "w", "",
		cli.Flag(cli.Optional, "What changed", "", ""))
	cmd.Flags().StringVarP(&o.why, "why", "W", "",
		cli.Flag(cli.Optional, "Why it changed", "", ""))
	cmd.Flags().StringArrayVarP(&o.files, "file", "f", nil,
		cli.Flag(cli.Conditional, "File to stage (repeatable)", "", ""))
	cmd.Flags().StringArrayVarP(&o.tickets, "ticket", "i", nil,
		cli.Flag(cli.Conditional, "Ticket this commit belongs to (repeatable; auto-detected from a bw-N branch)", "", ""))
	cmd.Flags().StringArrayVar(&o.trailers, "trailer", nil,
		cli.Flag(cli.Optional, "Extra trailer as key=value (repeatable; appended after the ticket trailers in the order given)", "key=value", ""))
	cmd.Flags().BoolVarP(&o.all, "all", "a", false,
		cli.Flag(cli.Optional, "Stage all changes", "", ""))
	cmd.Flags().BoolVar(&o.push, "push", false,
		cli.Flag(cli.Optional, "Push after committing", "", ""))
	return cmd
}

func gitPushCmd() *cli.Command {
	var force bool
	cmd := &cli.Command{
		Use:   "push",
		Short: "Push the current branch to its origin counterpart",
		Long: `Push the current branch to origin/<same-name>. It never pushes to a
different ref. The caller owns the decision to publish a feature or default
branch.

Use --force-with-lease to update the remote branch after a rebase.

Examples:
  bitwing tools git push
  bitwing tools git push --force-with-lease`,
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
			branch, err := resolvePushBranch(gitCmd)
			if err != nil {
				return err
			}
			if force && isDefaultBranch(branch) {
				return fmt.Errorf("refusing to force-update the default branch %q", branch)
			}
			if err := env.PreflightRemote(cmd.Context(), gitRoot, "bitwing tools git push"); err != nil {
				return err
			}
			args := []string{"push", "-u", "origin", branch}
			if force {
				args = []string{"push", "--force-with-lease", "-u", "origin", branch}
			}
			out, err := gitCmd(args...).CombinedOutput()
			if err != nil {
				return sandboxproxy.Explain(fmt.Errorf("push: %w\n%s", err, out), string(out))
			}
			return cliout.Record(cmd, map[string]any{"branch": branch, "pushed": true}, branch)
		},
	}
	cmd.Flags().BoolVar(&force, "force-with-lease", false,
		cli.Flag(cli.Optional, "Force-update the remote branch after a rebase (safe: refuses on a remote that moved)", "", ""))
	return cmd
}

func isDefaultBranch(branch string) bool {
	switch branch {
	case "main", "master":
		return true
	}
	return false
}

type quickCommitOptions struct {
	subject  string
	what     string
	why      string
	files    []string
	tickets  []string
	trailers []string
	all      bool
	push     bool

	// allowNoTicket lets a commit land without resolving a work ticket.
	allowNoTicket bool

	// preCommit runs after staging and before the commit, with the change already
	// in the index; a non-nil error aborts before anything is committed.
	preCommit    func(gitRoot string) error
	committedSHA string
}

func (o *quickCommitOptions) run(cmd *cli.Command, _ []string) error {
	args := o.files
	if o.subject == "" {
		return fmt.Errorf("--subject / -s is required\n  example: bitwing tools git commit -s \"fix: resolve race\" -f file.go")
	}

	if _, err := parseMessageFlag(o.subject); err != nil {
		return err
	}

	extra, err := parseTrailers(o.trailers)
	if err != nil {
		return err
	}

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

	// safety: resolved before staging, so a commit naming no resolvable ticket is
	// rejected before it touches the index.
	trailers, err := resolveCommitTrailers(cmd.Context(), gitCmd, o.tickets, !o.allowNoTicket)
	if err != nil {
		return err
	}

	gitDirOut, err := gitCmd("rev-parse", "--absolute-git-dir").Output()
	if err != nil {
		return fmt.Errorf("resolve the git directory: %w", err)
	}
	if err := withCommitLock(strings.TrimSpace(string(gitDirOut)), func() error {
		if len(args) > 0 {
			// safety: per-path, because a single `git add a b` aborts the whole batch
			// when one pathspec matches nothing, silently dropping its siblings' edits.
			for _, f := range args {
				if out, err := gitCmd("add", "--", f).CombinedOutput(); err != nil {
					diffOut, diffErr := gitCmd("diff", "--cached", "--name-only", "--", f).Output()
					if diffErr != nil || len(splitGitLines(string(diffOut))) == 0 {
						return fmt.Errorf("stage %s: %w\n%s", f, err, out)
					}
				}
			}
			fmt.Fprintf(os.Stderr, "%s staged %d file(s)\n", cli.Green("→"), len(args))

			// safety: a bare `git commit` writes the whole index, so anything staged
			// before this call would ride along unnamed.
			strays, err := stagedStrays(gitCmd, args)
			if err != nil {
				return err
			}
			if len(strays) > 0 {
				return fmt.Errorf("index has staged changes outside -f: %s\n  add them with -f or unstage them before committing",
					strings.Join(strays, ", "))
			}
		} else if o.all {
			if out, err := gitCmd("add", "-A").CombinedOutput(); err != nil {
				return fmt.Errorf("stage all: %w\n%s", err, out)
			}
			fmt.Fprintf(os.Stderr, "%s staged all changes\n", cli.Green("→"))
		}

		if o.preCommit != nil {
			if err := o.preCommit(gitRoot); err != nil {
				return err
			}
		}

		msg := o.subject
		if o.what != "" || o.why != "" {
			msg += "\n"
			if o.what != "" {
				msg += "\nWhat: " + o.what
			}
			if o.why != "" {
				msg += "\nWhy: " + o.why
			}
		}
		trailers = append(trailers, extra...)
		if len(trailers) > 0 {
			msg += "\n\n" + strings.Join(trailers, "\n")
		}

		commitOut, commitErr := gitCmd("commit", "-m", msg).CombinedOutput()
		if commitErr != nil {
			if strings.Contains(string(commitOut), "nothing to commit") {
				return fmt.Errorf("nothing to commit%s", alreadyCommitted(gitCmd, args))
			}
			return fmt.Errorf("commit: %w\n%s", commitErr, commitOut)
		}
		if out, err := gitCmd("rev-parse", "HEAD").Output(); err == nil {
			o.committedSHA = strings.TrimSpace(string(out))
		}
		return nil
	}); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "%s committed: %s\n", cli.Green("→"), o.subject)

	if o.push {
		branch, err := resolvePushBranch(gitCmd)
		if err != nil {
			return err
		}
		out, err := gitCmd("push", "-u", "origin", branch).CombinedOutput()
		if err != nil {
			return sandboxproxy.Explain(fmt.Errorf("push: %w\n%s", err, out), string(out))
		}
		fmt.Fprintf(os.Stderr, "%s pushed to %s\n", cli.Green("→"), branch)
	}

	if cmd.Name() == "commit" {
		return cliout.Record(cmd, map[string]any{"commit": o.committedSHA, "subject": o.subject, "pushed": o.push}, o.committedSHA)
	}
	return nil
}

// alreadyCommitted names the commit each file currently matches, so an
// invocation that lost its files to a concurrent one can see where they went.
func alreadyCommitted(gitCmd func(...string) *exec.Cmd, files []string) string {
	var lines []string
	for _, f := range files {
		out, err := gitCmd("log", "-1", "--format=%h %s", "--", f).Output()
		if err != nil || len(strings.TrimSpace(string(out))) == 0 {
			continue
		}
		lines = append(lines, fmt.Sprintf("  %s: %s", f, strings.TrimSpace(string(out))))
	}
	if len(lines) == 0 {
		return ""
	}
	return "; the named files match HEAD, last committed by\n" + strings.Join(lines, "\n")
}

func stagedStrays(gitCmd func(...string) *exec.Cmd, files []string) ([]string, error) {
	allOut, err := gitCmd("diff", "--cached", "--name-only").Output()
	if err != nil {
		return nil, fmt.Errorf("inspect staged files: %w", err)
	}
	all := splitGitLines(string(allOut))
	if len(all) == 0 {
		return nil, nil
	}

	matchedArgs := append([]string{"diff", "--cached", "--name-only", "--"}, files...)
	matchedOut, err := gitCmd(matchedArgs...).Output()
	if err != nil {
		return nil, fmt.Errorf("inspect staged files: %w", err)
	}
	matched := make(map[string]bool, len(all))
	for _, p := range splitGitLines(string(matchedOut)) {
		matched[p] = true
	}

	var strays []string
	for _, p := range all {
		if !matched[p] {
			strays = append(strays, p)
		}
	}
	return strays, nil
}

func splitGitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// resolvePushBranch must run through the -C-aware gitCmd the commit used;
// reading the process cwd would push the cwd's branch, not the target's.
func resolvePushBranch(gitCmd func(...string) *exec.Cmd) (string, error) {
	out, err := gitCmd("rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return "", fmt.Errorf("push: could not resolve branch to push: %w", err)
	}
	branch := strings.TrimSpace(string(out))
	if branch == "" {
		return "", fmt.Errorf("push: could not resolve branch to push")
	}
	return branch, nil
}

// parseTrailers turns --trailer key=value pairs into git trailer lines, keeping
// the order given so the same flags always produce the same message.
func parseTrailers(pairs []string) ([]string, error) {
	lines := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok || key == "" || value == "" {
			return nil, fmt.Errorf("--trailer %q must be key=value\n  example: --trailer \"Co-Authored-By=Ada <ada@example.com>\"", pair)
		}
		if strings.ContainsAny(key, " \t:") {
			return nil, fmt.Errorf("--trailer key %q cannot contain a space or a colon", key)
		}
		if strings.ContainsAny(pair, "\n") {
			return nil, fmt.Errorf("--trailer %q cannot span lines", pair)
		}
		lines = append(lines, key+": "+value)
	}
	return lines, nil
}

// resolveCommitTrailers builds a commit's work back-ref trailers from --ticket
// flags, else a bw-N or g-N branch. With requireTicket false, resolving nothing
// returns no trailers instead of an error.
func resolveCommitTrailers(ctx context.Context, gitCmd func(...string) *exec.Cmd, ticketFlags []string, requireTicket bool) ([]string, error) {
	branch := ""
	if out, err := gitCmd("rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		branch = strings.TrimSpace(string(out))
	}

	rawTickets := ticketFlags
	branchGroupID := int64(0)
	if len(rawTickets) == 0 {
		if id, ok := branchPrefixedID(branch, "bw-"); ok {
			rawTickets = []string{work.TicketKey(id)}
		} else if gid, ok := branchPrefixedID(branch, "g-"); ok {
			branchGroupID = gid
		}
	}

	if len(rawTickets) == 0 && branchGroupID == 0 {
		if !requireTicket {
			return nil, nil
		}
		return nil, fmt.Errorf("no ticket resolved for this commit\n  pass --ticket / -i BW-n, or commit from a bw-N-slug or g-N-slug branch\n  example: bitwing tools git commit -s \"fix: ...\" -i BW-3 -f file.go")
	}

	ledger, closeLedger, err := trailerLedgerFor(ctx)
	if err != nil {
		return nil, err
	}
	defer closeLedger()

	return commitTrailersFrom(ctx, ledger, rawTickets, branchGroupID)
}

// trailerLedger answers what a commit trailer asks of the ledger, wherever
// the ledger lives. Keys travel raw, as the caller typed them, because only
// the ledger knows its own key prefix.
type trailerLedger interface {
	// ticketGroup confirms the ticket exists and returns its canonical key and
	// its group key, "" for an ungrouped ticket.
	ticketGroup(ctx context.Context, raw string) (key, group string, err error)
	// groupKey confirms the group exists and returns its canonical key.
	groupKey(ctx context.Context, id int64) (string, error)
}

// ledgerTrailers resolves commit trailers through the ledger the profile
// names, so a client machine's commits name tickets that live on the host.
type ledgerTrailers struct{ l ledger.Ledger }

func (t ledgerTrailers) ticketGroup(ctx context.Context, raw string) (string, string, error) {
	resolved, err := t.l.ResolveTicket(ctx, ledger.ResolveTicketRequest{Key: raw})
	if err != nil {
		return "", "", fmt.Errorf("ticket %s: %w", raw, err)
	}
	return resolved.Key, resolved.Group, nil
}

func (t ledgerTrailers) groupKey(ctx context.Context, id int64) (string, error) {
	resp, err := t.l.GroupKey(ctx, ledger.GroupKeyRequest{ID: id})
	if err != nil {
		return "", fmt.Errorf("group %s: %w", work.GroupKey(id), err)
	}
	return resp.Key, nil
}

// trailerLedgerFor follows the profile even though tools git commit is a
// local command: the tickets a commit names live wherever the ledger does.
func trailerLedgerFor(ctx context.Context) (trailerLedger, func(), error) {
	l, err := openLedgerRouting(ctx, !remoteBypassed())
	if err != nil {
		return nil, nil, err
	}
	return ledgerTrailers{l: l}, func() { _ = l.Close() }, nil
}

func commitTrailersFrom(ctx context.Context, ledger trailerLedger, rawTickets []string, branchGroupID int64) ([]string, error) {
	var ticketKeys []string
	seen := map[string]bool{}
	var groupKeys []string
	groupSeen := map[string]bool{}
	addGroup := func(key string) {
		if key != "" && !groupSeen[key] {
			groupSeen[key] = true
			groupKeys = append(groupKeys, key)
		}
	}
	for _, raw := range rawTickets {
		key, group, err := ledger.ticketGroup(ctx, raw)
		if err != nil {
			return nil, err
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		ticketKeys = append(ticketKeys, key)
		addGroup(group)
	}
	if branchGroupID != 0 {
		key, err := ledger.groupKey(ctx, branchGroupID)
		if err != nil {
			return nil, err
		}
		addGroup(key)
	}

	var lines []string
	if len(ticketKeys) > 0 {
		lines = append(lines, "Tickets: "+strings.Join(ticketKeys, ", "))
	}
	if len(groupKeys) > 0 {
		lines = append(lines, "Group: "+strings.Join(groupKeys, ", "))
	}
	return lines, nil
}

// branchPrefixedID reads the key from a bw-N or g-N branch, with or without
// the -slug the landing convention appends.
func branchPrefixedID(branch, prefix string) (int64, bool) {
	b := strings.ToLower(strings.TrimSpace(branch))
	if !strings.HasPrefix(b, prefix) {
		return 0, false
	}
	digits, _, _ := strings.Cut(b[len(prefix):], "-")
	id, err := strconv.ParseInt(digits, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func configCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "config",
		Short: "View and edit configuration, including env setup",
	}
	cmd.AddCommand(configShowCmd(), configSetCmd())
	return cmd
}

func configSetCmd() *cli.Command {
	var uploadCommand, downloadCommand, keyPrefix string
	var keepCount int
	cmd := &cli.Command{
		Use:   "set",
		Short: "Set a configuration value",
		Long: `Set one or more configuration values. Only the flags you pass change;
the rest is preserved. Run 'config show' to read the current values.

User config (~/.bitwing/config.yaml): --backup-keep-count,
--backup-upload-command, and --backup-download-command. The ticket key prefix (--key-prefix) is tracker-wide
and stored in the database, so each tracker mints its own namespace; it renames
the namespace only, leaving ticket numbers stable.

Examples:
  bitwing config set --backup-keep-count 14
  bitwing config set --backup-upload-command "aws s3 cp {} s3://my-bucket/"
  bitwing config set --backup-download-command "aws s3 cp s3://my-bucket/latest.db {}"
  bitwing config set --key-prefix PAY`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			f := cmd.Flags()
			backupChanged := f.Changed("backup-keep-count") || f.Changed("backup-upload-command") || f.Changed("backup-download-command")
			if !backupChanged && !f.Changed("key-prefix") {
				return fmt.Errorf("nothing to set: pass --backup-keep-count, --backup-upload-command, --backup-download-command, or --key-prefix")
			}
			if f.Changed("key-prefix") {
				s, err := openLocalStore(cmd.Context())
				if err != nil {
					return err
				}
				defer func() { _ = s.Close() }()
				_, err = s.SetKeyPrefix(cmd.Context(), keyPrefix)
				if err != nil {
					return err
				}
			}
			if !backupChanged {
				return emitConfiguration(cmd)
			}
			cfg, err := bitwingconfig.Load()
			if err != nil {
				return err
			}
			if f.Changed("backup-keep-count") {
				if keepCount < 0 {
					return fmt.Errorf("backup keep-count cannot be negative")
				}
				cfg.Backup.KeepCount = keepCount
			}
			if f.Changed("backup-upload-command") {
				cfg.Backup.UploadCommand = uploadCommand
			}
			if f.Changed("backup-download-command") {
				cfg.Backup.DownloadCommand = downloadCommand
			}
			if err := bitwingconfig.Save(cfg); err != nil {
				return err
			}
			return emitConfiguration(cmd)
		},
	}
	cmd.Flags().IntVar(&keepCount, "backup-keep-count", 0, cli.Flag(cli.Optional, "Local snapshots to retain", "14", ""))
	cmd.Flags().StringVar(&uploadCommand, "backup-upload-command", "", cli.Flag(cli.Optional, "Command run after each snapshot, {} is the path", "", ""))
	cmd.Flags().StringVar(&downloadCommand, "backup-download-command", "", cli.Flag(cli.Optional, "Command backup pull runs to fetch latest.db, {} is the destination", "", ""))
	cmd.Flags().StringVar(&keyPrefix, "key-prefix", "", cli.Flag(cli.Optional, "Tracker-wide ticket key prefix (renames the namespace, e.g. PAY)", "PAY", "BW"))
	return cmd
}

func configShowCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "show",
		Short: "Print current configuration",
		Args:  cli.NoArgs,
		RunE:  func(cmd *cli.Command, _ []string) error { return emitConfiguration(cmd) },
	}
	return cmd
}

type configurationReport struct {
	Profile        string `json:"profile"`
	Remote         string `json:"remote,omitempty"`
	Data           string `json:"data,omitempty"`
	KeyPrefix      string `json:"key_prefix,omitempty"`
	BackupKeep     int    `json:"backup_keep"`
	BackupUpload   string `json:"backup_upload,omitempty"`
	BackupDownload string `json:"backup_download,omitempty"`
}

func emitConfiguration(cmd *cli.Command) error {
	format, err := cliout.Resolve(cmd)
	if err != nil {
		return err
	}
	cfg, err := bitwingconfig.Load()
	if err != nil {
		return err
	}
	r := configurationReport{Profile: bitwingconfig.LocalProfileName, BackupKeep: cfg.Backup.EffectiveKeepCount(), BackupUpload: cfg.Backup.UploadCommand, BackupDownload: cfg.Backup.DownloadCommand}
	var route *bitwingconfig.HTTPRemote
	if !remoteBypassed() {
		route, err = cfg.HTTPRoute()
		if err != nil {
			return err
		}
		r.Profile = cfg.CurrentProfileName()
	}
	if route != nil {
		r.Remote = route.URL
	} else {
		r.Data = work.DBPath()
		if s, err := openLocalStore(cmd.Context()); err == nil {
			r.KeyPrefix, err = s.KeyPrefix(cmd.Context())
			_ = s.Close()
			if err != nil {
				return err
			}
		}
	}
	out := cmd.OutOrStdout()
	switch format {
	case cliout.JSON:
		return cliout.EmitJSON(out, r)
	case cliout.Plain:
		fmt.Fprintln(out, r.Profile)
	default:
		fmt.Fprintf(out, "\nLedger:\n  profile: %s\n", r.Profile)
		if r.Remote != "" {
			fmt.Fprintf(out, "  remote: %s\n", r.Remote)
		} else {
			fmt.Fprintf(out, "  data: %s\n\nTracker:\n  key prefix: %s (e.g. %s-12)\n", r.Data, r.KeyPrefix, r.KeyPrefix)
		}
		fmt.Fprintf(out, "\nLocal backup:\n  keep:     %d snapshots\n  upload:   %s\n  download: %s\n", r.BackupKeep, r.BackupUpload, r.BackupDownload)
	}
	return nil
}

func initCmd() *cli.Command {
	var force bool
	cmd := &cli.Command{
		Use:   "init",
		Short: "Create or top up bitwing's config files",
		Long: `One-time setup, safe to re-run. Ensures ~/.bitwing/config.yaml exists
and records source_dir when run inside a Bitwing checkout.

A missing file is written with defaults. An existing file is topped up additively:
only top-level keys that defaults added since it was written are inserted, and
every key you already have is preserved untouched. Pass --force to overwrite it
with fresh defaults.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			out := cmd.OutOrStdout()
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}

			jsonRes, err := bitwingconfig.InitFile(force, env.CheckoutSourceDir())
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				return cliout.EmitJSON(out, map[string]any{"path": jsonRes.Path, "created": jsonRes.Created, "rewritten": jsonRes.Rewritten, "added_keys": jsonRes.AddedKeys, "source_dir": jsonRes.SourceDir})
			}
			if format == cliout.Plain {
				_, err := fmt.Fprintln(out, jsonRes.SourceDir)
				return err
			}
			reportInit(out, "~/.bitwing/config.yaml", jsonRes.Created, jsonRes.Rewritten, jsonRes.AddedKeys, jsonRes.UpToDate())

			if jsonRes.SourceDir == "" {
				fmt.Fprintln(out, "source_dir is unset. Set it in ~/.bitwing/config.yaml or set BITWING_SRC to use a source checkout.")
			} else {
				fmt.Fprintf(out, "%s source_dir: %s\n", cli.Green("→"), jsonRes.SourceDir)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false,
		cli.Flag(cli.Optional, "Overwrite existing config files with fresh defaults", "", ""))
	return cmd
}

func reportInit(out io.Writer, label string, created, rewritten bool, added []string, upToDate bool) {
	switch {
	case created:
		fmt.Fprintf(out, "%s created %s\n", cli.Green("→"), label)
	case rewritten:
		fmt.Fprintf(out, "%s rewritten %s\n", cli.Green("→"), label)
	case upToDate:
		fmt.Fprintf(out, "%s %s up to date\n", cli.Green("→"), label)
	default:
		fmt.Fprintf(out, "%s updated %s (+%s)\n", cli.Green("→"), label, strings.Join(added, ", "))
	}
}

type serveOptions struct {
	addr    string
	uiPort  string
	db      string
	token   string
	noUI    bool
	dev     bool
	pidFile string
	// localDB is set when the caller named a database, which pins start to a
	// local server even with a remote configured.
	localDB bool
	// proxy is the remote API a start stands in for; empty for a local daemon.
	proxy string

	noScheduledBackups bool
}

func (o *serveOptions) dashboardPort() string {
	if o.noUI {
		return ""
	}
	return o.uiPort
}

// defaultServeAddr must stay spelled identically in bin/build-frontend.sh: the
// dashboard bundle bakes it in, and a different spelling makes builds stale.
const defaultServeAddr = "127.0.0.1:3201"

func defaultServeOptions() *serveOptions {
	return &serveOptions{addr: defaultServeAddr, uiPort: "3200", db: work.DBPath()}
}

func addServeFlags(cmd *cli.Command, o *serveOptions) {
	defaults := defaultServeOptions()
	cmd.Flags().StringVarP(&o.addr, "addr", "a", defaults.addr,
		cli.Flag(cli.Optional, "API listen address; loopback by default", "", defaultServeAddr))
	cmd.Flags().StringVar(&o.uiPort, "ui-port", defaults.uiPort,
		cli.Flag(cli.Optional, "Frontend UI port", "", "3200"))
	cmd.Flags().BoolVar(&o.noUI, "no-ui", false,
		cli.Flag(cli.Optional, "Skip starting the frontend", "", ""))
	cmd.Flags().BoolVar(&o.dev, "dev", false,
		cli.Flag(cli.Optional, "Serve the frontend with the Next dev server (hot reload, unminified) instead of the production build", "", ""))
	cmd.Flags().StringVar(&o.db, "db", defaults.db,
		cli.Flag(cli.Optional, "SQLite database path", "", "~/.bitwing/bitwing.db"))
	cmd.Flags().StringVar(&o.token, "token", "",
		cli.Flag(cli.Optional, "Bearer token gating the API (or set BITWING_API_TOKEN env); required to bind beyond loopback", "", ""))
}

// apiTokenFile holds the server's bearer token beside the ledger, so a daemon
// bound beyond loopback keeps it across restarts without it appearing in ps.
const apiTokenFile = "api.token"

// resolveAPIToken is the flag, else the environment, else apiTokenFile.
func resolveAPIToken(flag string) string {
	if flag != "" {
		return flag
	}
	if env := os.Getenv("BITWING_API_TOKEN"); env != "" {
		return env
	}
	dir, err := bitwingconfig.StateDir()
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, apiTokenFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func checkExposure(addr, token string) error {
	if config.LoopbackOnly(addr) || token != "" {
		return nil
	}
	return fmt.Errorf("addr %q exposes the API beyond loopback with no token; set --token / BITWING_API_TOKEN, or bind loopback (127.0.0.1:3201)", addr)
}

func serveCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "serve",
		Short: "Manage the bitwing API server and frontend",
		Long: `Manage the API server and frontend. All state is in SQLite; no database
server is needed.

  bitwing serve start    start the background server, or with a
                         remote configured, proxy that host's API under the local dashboard
  bitwing serve stop     stop the background server
  bitwing serve restart  restart it, or start if absent
  bitwing serve status   report whether it is running
  bitwing serve logs     show its log (--follow to stream)
  bitwing serve run      run in the foreground`,
	}
	cmd.AddCommand(serveStartCmd(), serveStopCmd(), serveRestartCmd(), serveStatusCmd(), serveLogsCmd(), serveRunCmd())
	return cmd
}

func serveRunCmd() *cli.Command {
	o := &serveOptions{}
	cmd := &cli.Command{
		Use:   "run",
		Short: "Run the server in the foreground",
		Args:  cli.NoArgs,
		RunE:  o.run,
	}
	addServeFlags(cmd, o)
	cmd.Flags().BoolVar(&o.noScheduledBackups, "no-scheduled-backups", false, cli.Flag(cli.Optional, "Leave automatic backups to an external scheduler", "", ""))
	cmd.Flags().StringVar(&o.pidFile, "pid-file", "", "")
	_ = cmd.Flags().MarkHidden("pid-file")
	cmd.Flags().StringVar(&o.proxy, "proxy", "", "")
	_ = cmd.Flags().MarkHidden("proxy")
	return cmd
}

func (o *serveOptions) run(cmd *cli.Command, _ []string) error {
	if err := cliout.RequirePlain(cmd); err != nil {
		return err
	}
	apiToken := resolveAPIToken(o.token)
	var err error
	if o.proxy == "" {
		err = checkExposure(o.addr, apiToken)
	}
	if err != nil {
		return err
	}

	userConfig, err := bitwingconfig.Load()
	if err != nil {
		return err
	}
	cfg := config.Config{
		OwnerActor:    userConfig.DashboardActor(),
		HTTPAddr:      o.addr,
		DashboardPort: o.dashboardPort(),
		DatabasePath:  o.db,
		APIToken:      apiToken,
		RoutesAway:    ledgerRoutesAway,
	}

	ctx := context.Background()
	var server ledgerServer
	if o.proxy != "" {
		server, err = newProxyServer(o)
	} else {
		server, err = app.NewServer(ctx, cfg)
	}
	if err != nil {
		return fmt.Errorf("create server: %w", err)
	}

	if o.pidFile != "" {
		if err := os.WriteFile(o.pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
			return fmt.Errorf("write pid file: %w", err)
		}
		defer func() { _ = os.Remove(o.pidFile) }()
	}
	if paths, err := resolveServePaths(); err == nil {
		// safety: named for this pid and cleared on the way out, so a throwaway run
		// neither speaks for another daemon nor evicts one.
		defer writeRunningServeRecord(paths.runs, o)()
	}

	frontendDir := findFrontendDir()
	if !o.noUI && frontendDir == "" {
		return errFrontendDirectory
	}
	if !o.noUI && !o.dev {
		if err := ensureFrontendBuild(os.Stderr, frontendDir, apiBaseURL(o.addr)); err != nil {
			return err
		}
	}

	errChan := make(chan error, 2)
	doneChan := make(chan struct{})

	if o.proxy == "" && !o.noScheduledBackups {
		stopBackups := startBackupTicker(o.db)
		defer stopBackups()
	}

	go func() {
		logger.Info("server starting", map[string]any{"addr": cfg.HTTPAddr})
		if err := server.ListenAndServe(); err != nil {
			errChan <- fmt.Errorf("api: %w", err)
		}
		close(doneChan)
	}()

	var uiCmd *exec.Cmd
	if !o.noUI && frontendDir != "" {
		apiURL := apiBaseURL(o.addr)
		argv := frontendCommand(o.dev, o.uiPort)
		uiCmd = exec.Command(argv[0], argv[1:]...)
		uiCmd.Dir = frontendDir
		uiCmd.Env = append(serveChildEnv(os.Environ(), apiToken), "NEXT_PUBLIC_API_BASE_URL="+apiURL)
		uiCmd.Stdout = os.Stdout
		uiCmd.Stderr = os.Stderr
		// hack: own process group, so the whole pnpm->next->node tree can be signaled
		// at once: pnpm does not forward a signal to its node child.
		uiCmd.SysProcAttr = detachSysProcAttr()

		if err := uiCmd.Start(); err != nil {
			return fmt.Errorf("start frontend: %w", err)
		} else {
			fmt.Fprintf(os.Stderr, "\n  bitwing\n  ├─ API: %s\n  └─ UI:  http://localhost:%s%s\n\n", apiBaseURL(o.addr), o.uiPort, uiModeSuffix(o.dev))
			// safety: backstop for every return path: without it a panicked or
			// hard-exited server leaves the Next server orphaned, holding the UI port.
			defer func() {
				if uiCmd.Process != nil {
					_ = terminateProcessTree(uiCmd.Process.Pid)
				}
			}()
			go func() {
				if err := uiCmd.Wait(); err != nil {
					fmt.Fprintf(os.Stderr, "frontend exited: %v\n", err)
					errChan <- fmt.Errorf("frontend: %w", err)
					return
				}
				errChan <- fmt.Errorf("frontend exited")
			}()
		}
	} else {
		fmt.Fprintf(os.Stderr, "\n  bitwing API: %s\n\n", apiBaseURL(o.addr))
		if o.noUI {
			fmt.Fprintln(os.Stderr, "  (frontend disabled with --no-ui)")
		} else if frontendDir == "" {
			fmt.Fprintln(os.Stderr, "  (frontend directory not found)")
		}
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigChan:
		logger.Info("shutting down", map[string]any{"signal": sig.String()})
		if uiCmd != nil && uiCmd.Process != nil {
			_ = yieldProcessTree(uiCmd.Process.Pid)
		}
		shutCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		<-doneChan
	case err := <-errChan:
		if uiCmd != nil && uiCmd.Process != nil {
			_ = yieldProcessTree(uiCmd.Process.Pid)
		}
		return fmt.Errorf("server: %w", err)
	}

	return nil
}

// findFrontendDir prefers the configured checkout over the enclosing checkout.
func findFrontendDir() string {
	src, _ := sourceDir()
	return findFrontendDirFrom(src, env.CheckoutSourceDir())
}

func findFrontendDirFrom(sourceRoot, checkoutRoot string) string {
	for _, root := range []string{sourceRoot, checkoutRoot} {
		if !env.IsBitwingCheckout(root) {
			continue
		}
		dir := filepath.Join(root, "frontend")
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir
		}
	}
	return ""
}

// Share the subject limit between help and validation to keep them in sync.
const maxCommitSubject = 72

// parseMessageFlag accepts "type: title", "type(scope): title", or either with
// a trailing `!` before the colon for a breaking change.
func parseMessageFlag(msg string) (string, error) {
	const validTypesHelp = "feat, fix, refactor, test, docs, chore, build, ci, style, perf"

	lines := strings.SplitN(msg, "\n", 2)
	title := strings.TrimSpace(lines[0])

	parts := strings.SplitN(title, ":", 2)
	if len(parts) != 2 {
		return "", fmt.Errorf("commit message must use conventional format: type: description, type(scope): description, or append ! before : for breaking changes\n  valid types: %s", validTypesHelp)
	}

	prefix := strings.TrimSpace(parts[0])
	description := strings.TrimSpace(parts[1])

	typeAndScope := strings.TrimSuffix(prefix, "!")

	commitType := typeAndScope
	if open := strings.Index(typeAndScope, "("); open != -1 {
		if !strings.HasSuffix(typeAndScope, ")") {
			return "", fmt.Errorf("invalid scope syntax %q (expected type(scope): description, optionally with ! for breaking)", prefix)
		}
		scope := typeAndScope[open+1 : len(typeAndScope)-1]
		if strings.TrimSpace(scope) == "" {
			return "", fmt.Errorf("scope cannot be empty in %q", prefix)
		}
		commitType = strings.TrimSpace(typeAndScope[:open])
	}

	valid := map[string]bool{
		"feat": true, "fix": true, "refactor": true, "test": true, "docs": true, "chore": true,
		"build": true, "ci": true, "style": true, "perf": true,
	}
	if !valid[commitType] {
		return "", fmt.Errorf("invalid commit type %q\n  valid types: %s", commitType, validTypesHelp)
	}

	if description == "" {
		return "", fmt.Errorf("commit description is required after the type")
	}

	if len(title) > maxCommitSubject {
		return "", fmt.Errorf("commit subject is %d characters, %d over the %d-character limit\n  subject: %s",
			len(title), len(title)-maxCommitSubject, maxCommitSubject, title)
	}

	return msg, nil
}

package main

import (
	"context"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"

	"golang.org/x/sys/unix"
)

const bitwingModule = "github.com/wingstack-dev/bitwing/backend"

type buildIdentity struct {
	Version  string `json:"version,omitempty"`
	Revision string `json:"revision,omitempty"`
	Dirty    *bool  `json:"dirty,omitempty"`
	Path     string `json:"path,omitempty"`
}

type updateCheckReport struct {
	Kind          string        `json:"kind"`
	Tool          string        `json:"tool"`
	Target        string        `json:"target"`
	Strategy      string        `json:"strategy"`
	Status        string        `json:"status"`
	Installed     buildIdentity `json:"installed"`
	Available     buildIdentity `json:"available"`
	Reason        string        `json:"reason,omitempty"`
	BlockedReason string        `json:"blocked_reason,omitempty"`
}

type versionCard struct {
	versionReport
	Source     buildIdentity   `json:"source"`
	Comparison string          `json:"comparison"`
	Reason     string          `json:"comparison_reason,omitempty"`
	Project    *versionProject `json:"project,omitempty"`
}

type versionProject struct {
	Path   string `json:"path"`
	Root   string `json:"root,omitempty"`
	Branch string `json:"branch,omitempty"`
}

type updateCheckError struct{ status string }

func (e updateCheckError) Error() string { return "local update check: " + e.status }
func (e updateCheckError) ExitCode() int {
	if e.status == "update_available" {
		return 1
	}
	return 2
}

func localVersionCheck(ctx context.Context, source string, installed versionReport) updateCheckReport {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r := updateCheckReport{Kind: "update_check", Tool: "bitwing", Target: "cli", Strategy: "source", Status: "unknown", Installed: buildIdentity{Revision: installed.VCSRevision, Path: installed.Binary}}
	if installed.Installed != "" && installed.Installed != "unknown" && installed.Installed != "(devel)" {
		r.Installed.Version = installed.Installed
	}
	if installed.VCSRevision != "" || installed.Dirty {
		dirty := installed.Dirty
		r.Installed.Dirty = &dirty
	}
	unknown := func(reason string) updateCheckReport {
		if ctx.Err() != nil {
			reason = "local source check timed out"
		}
		r.Reason = reason
		return r
	}
	if source == "" {
		return unknown("local source path is unavailable")
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return unknown("cannot resolve local source path")
	}
	r.Available.Path = abs
	module, err := versionModuleBytes(filepath.Join(abs, "backend", "go.mod"))
	if err != nil || !versionSourceModule(string(module), bitwingModule) {
		return unknown("local source is missing or is not a Bitwing checkout")
	}
	for _, guard := range []struct{ pattern, reason string }{
		{`^(remote\..*\.promisor|extensions\.partialclone)$`, "partial clone cannot be checked without risking an object fetch"},
		{`^filter\..*\.(clean|process)$`, "Git clean/process filters prevent a read-only worktree check"},
	} {
		value, e := versionGit(ctx, abs, "config", "--includes", "--get-regexp", guard.pattern)
		if value != "" {
			return unknown(guard.reason)
		}
		var exit *exec.ExitError
		if e != nil && (!errors.As(e, &exit) || exit.ExitCode() != 1) {
			return unknown("local Git configuration is unavailable")
		}
	}

	gitRoot, e := versionGit(ctx, abs, "rev-parse", "--show-toplevel")
	sourceRoot, sourceErr := filepath.EvalSymlinks(abs)
	canonicalGit, gitErr := filepath.EvalSymlinks(gitRoot)
	if e != nil || sourceErr != nil || gitErr != nil || sourceRoot != canonicalGit {
		return unknown("configured source is not the native repository root")
	}
	replacements, e := versionGit(ctx, abs, "replace", "--list")
	if e != nil || replacements != "" {
		return unknown("replacement refs prevent a trustworthy revision comparison")
	}
	if os.Getenv("GIT_GRAFT_FILE") != "" {
		return unknown("custom Git grafts prevent a trustworthy revision comparison")
	}
	common, e := versionGit(ctx, abs, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil {
		return unknown("local Git directory is unavailable")
	}
	if _, e = os.Lstat(filepath.Join(common, "info", "grafts")); e == nil || !os.IsNotExist(e) {
		return unknown("Git grafts prevent a trustworthy revision comparison")
	}
	r.Available.Revision, err = versionGit(ctx, abs, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return unknown("local source revision is unavailable")
	}
	entries, err := versionGit(ctx, abs, "ls-files", "--stage", "-z")
	if err != nil {
		return unknown("local source index is unavailable")
	}
	for _, entry := range strings.Split(entries, "\x00") {
		if strings.HasPrefix(entry, "160000 ") {
			return unknown("submodule configuration prevents a read-only worktree check")
		}
	}
	flags, err := versionGit(ctx, abs, "ls-files", "-v", "-z")
	if err != nil {
		return unknown("local source index flags are unavailable")
	}
	for _, entry := range strings.Split(flags, "\x00") {
		if len(entry) > 0 && (entry[0] == 'S' || (entry[0] >= 'a' && entry[0] <= 'z')) {
			return unknown("index flags hide worktree changes")
		}
	}
	status, err := versionGit(ctx, abs, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return unknown("local source worktree status is unavailable")
	}
	dirty := status != ""
	r.Available.Dirty = &dirty
	if installed.VCSRevision == "" {
		return unknown("selected binary has no stamped revision")
	}
	if _, e := hex.DecodeString(installed.VCSRevision); e != nil || (len(installed.VCSRevision) != 40 && len(installed.VCSRevision) != 64) {
		return unknown("executing revision is not a full Git object identity")
	}
	if installed.Dirty || dirty {
		return unknown("uncommitted build or source content cannot be compared by revision")
	}
	shallow, err := versionGit(ctx, abs, "rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "false" {
		return unknown("local source history is shallow or unavailable")
	}
	counts, err := versionGit(ctx, abs, "rev-list", "--left-right", "--count", "--end-of-options", installed.VCSRevision+"..."+r.Available.Revision)
	if err != nil {
		return unknown("installed revision is unavailable in local source history")
	}
	fields := strings.Fields(counts)
	if len(fields) != 2 {
		return unknown("local revision comparison is unavailable")
	}
	left, err := strconv.Atoi(fields[0])
	if err != nil {
		return unknown("local revision comparison is unavailable")
	}
	right, err := strconv.Atoi(fields[1])
	if err != nil {
		return unknown("local revision comparison is unavailable")
	}
	switch {
	case left > 0 && right > 0:
		r.Status = "diverged"
		r.Reason = "installed build and local source have diverged"
	case left > 0:
		r.Status = "ahead"
		r.Reason = "installed build is ahead of the configured local source"
	case right > 0:
		r.Status = "update_available"
		r.Reason = "configured local source contains commits after the installed build"
	default:
		r.Status = "current"
		r.Reason = "clean installed revision matches the configured local source"
	}
	return r
}

func versionGit(ctx context.Context, dir string, args ...string) (string, error) {
	command := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-C", dir}, args...)...)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.HasPrefix(key, "GIT_") {
			command.Env = append(command.Env, entry)
		}
	}
	command.Env = append(command.Env, "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_REPLACE_OBJECTS=1")
	command.WaitDelay = 100 * time.Millisecond
	out, err := command.Output()
	return strings.TrimSpace(string(out)), err
}

func versionSourceModule(body, want string) bool {
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "module" {
			continue
		}
		name := fields[1]
		if strings.HasPrefix(name, "\"") {
			value, err := strconv.Unquote(name)
			if err != nil {
				return false
			}
			name = value
		}
		return name == want
	}
	return false
}

func callerVersionProject(ctx context.Context) *versionProject {
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	p := &versionProject{Path: cwd}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	p.Root, _ = versionGit(ctx, cwd, "rev-parse", "--show-toplevel")
	if p.Root != "" {
		p.Branch, _ = versionGit(ctx, cwd, "symbolic-ref", "--quiet", "--short", "HEAD")
	}
	return p
}

func emitUpdateCheck(w io.Writer, mode cliout.Format, r updateCheckReport) error {
	switch mode {
	case cliout.JSON:
		return json.NewEncoder(w).Encode(r)
	case cliout.Plain:
		_, err := fmt.Fprintln(w, r.Status)
		return err
	default:
		_, err := fmt.Fprintf(w, "Bitwing update check\n  Installed  %s\n  Binary     %s\n  Source     %s\n  Revision   %s\n  Status     %s\n  Scope      configured local checkout; remote freshness not checked\n  Reason     %s\n", identityLabel(r.Installed), r.Installed.Path, r.Available.Path, identityLabel(r.Available), r.Status, r.Reason)
		return err
	}
}

func identityLabel(v buildIdentity) string {
	label := shortRev(v.Revision)
	if label == "" {
		label = v.Version
	}
	if label == "" {
		label = "unknown"
	}
	if v.Dirty != nil && *v.Dirty {
		label += " (dirty)"
	}
	return label
}

func commandFailureCode(err error, args []string) int {
	var serviceErr serveExit
	if errors.As(err, &serviceErr) {
		return serviceErr.code
	}
	var checkError updateCheckError
	if errors.As(err, &checkError) {
		return checkError.ExitCode()
	}
	target, rest, findErr := newRootCmd().Find(args)
	if findErr == nil && target != nil && target.Parent() != nil && target.Parent().Name() == "serve" {
		return 2
	}
	if findErr == nil && target != nil && target.Name() == "update" && target.Parent() != nil && target.Parent().Parent() == nil {
		for _, arg := range rest {
			if arg == "--" {
				break
			}
			if arg == "--check" || (strings.HasPrefix(arg, "--check=") && arg != "--check=false") {
				return 2
			}
		}
	}
	return 1
}

func versionModuleBytes(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("module declaration is not regular")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("module declaration is not regular")
	}
	body, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if len(body) > 1024*1024 {
		return nil, fmt.Errorf("module declaration too large")
	}
	return body, err
}

func buildIdentityOnDisk(path string) (buildIdentity, string) {
	identity := buildIdentity{Path: path}
	info, err := readExecutableMetadata(path)
	if err != nil {
		return identity, "installed binary metadata is unavailable"
	}
	if info.Path != bitwingModule+"/cmd/bitwing" {
		return identity, "installed binary is not a Bitwing command"
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		identity.Version = info.Main.Version
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			identity.Revision = setting.Value
		case "vcs.modified":
			dirty := setting.Value == "true"
			identity.Dirty = &dirty
		}
	}
	if identity.Revision == "" && identity.Version == "" {
		return identity, "installed binary has no stamped revision or release version"
	}
	return identity, ""
}

type updateReceipt struct {
	Kind         string        `json:"kind"`
	Tool         string        `json:"tool"`
	Target       string        `json:"target"`
	Strategy     string        `json:"strategy"`
	Status       string        `json:"status"`
	Before       buildIdentity `json:"before"`
	After        buildIdentity `json:"after"`
	Reason       string        `json:"reason,omitempty"`
	ServeRestart string        `json:"serve_restart,omitempty"`
}

func primaryBuildIdentity(v buildIdentity) string {
	if v.Revision != "" {
		return v.Revision
	}
	if v.Version != "" {
		return v.Version
	}
	return "unknown"
}

func selectedVersionSource(dir string) string {
	if dir != "" {
		return dir
	}
	source, _ := sourceDir()
	return source
}

func sourceSelectionArgs(cmd *cli.Command, args []string) error {
	if err := cli.NoArgs(cmd, args); err != nil {
		return err
	}
	for _, name := range []string{"dir", "to"} {
		if flag := cmd.Flags().Lookup(name); flag != nil && flag.Changed && flag.Value.String() == "" {
			return fmt.Errorf("--%s needs a nonempty value", name)
		}
	}
	return nil
}

func localTargetCheck(ctx context.Context, source string, target updateTarget) updateCheckReport {
	report := localVersionCheck(ctx, source, targetBuildForComparison(target))
	report.Installed = target.Identity
	if target.Reason != "" {
		report.Status = "unknown"
		report.Reason = target.Reason
		return report
	}
	if target.Missing && report.Available.Revision != "" && report.Available.Dirty != nil && report.Reason == "selected binary has no stamped revision" {
		report.Status = "update_available"
		report.Reason = "install target missing"
	}
	return report
}

func readExecutableMetadata(path string) (*debug.BuildInfo, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || unix.Access(path, unix.X_OK) != nil {
		return nil, fmt.Errorf("not a readable executable")
	}
	return buildinfo.Read(file)
}

func updateCheckOutcome(err error) bool {
	var outcome updateCheckError
	return errors.As(err, &outcome)
}

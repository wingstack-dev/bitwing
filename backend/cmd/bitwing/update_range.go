package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/staleness"
)

type updateAction int

const (
	actionProceed updateAction = iota
	actionPrompt
	actionRefuse
)

// updateGate decides how a range is applied: a clean range always proceeds; a
// breaking one needs --yes or a TTY prompt, and is never applied unattended.
func updateGate(hasBreaking, yes, tty bool) updateAction {
	switch {
	case !hasBreaking, yes:
		return actionProceed
	case tty:
		return actionPrompt
	default:
		return actionRefuse
	}
}

// reviewRange summarizes the commits between the installed binary and the
// target and decides whether to proceed. An unknown, dirty, or unreadable
// installed commit leaves no range to reason about, so it proceeds with a note.
func reviewRange(w io.Writer, dir, installed, target string, dirty, yes bool) (bool, error) {
	if installed == "" {
		fmt.Fprintln(w, "bitwing: binary has no build commit; installing without a change summary")
		return true, nil
	}
	if dirty {
		fmt.Fprintln(w, "bitwing: binary built from a modified tree; installing without a change summary")
		return true, nil
	}

	changes, err := staleness.Changes(dir, installed, target)
	if err != nil {
		fmt.Fprintf(w, "bitwing: cannot read %s..%s (%v); installing anyway\n", shortRev(installed), shortRev(target), err)
		return true, nil
	}
	downgrade := false
	from, dest := installed, target
	if len(changes) == 0 {
		if rev, rerr := staleness.Changes(dir, target, installed); rerr == nil && len(rev) > 0 {
			changes, downgrade, from, dest = rev, true, target, installed
		}
	}
	if len(changes) == 0 {
		fmt.Fprintf(w, "bitwing: %s and %s share no linear range; installing anyway\n", shortRev(installed), shortRev(target))
		return true, nil
	}

	var breaking []staleness.Change
	feats, fixes := 0, 0
	for _, c := range changes {
		if c.Breaking {
			breaking = append(breaking, c)
		}
		switch c.Type {
		case "feat":
			feats++
		case "fix":
			fixes++
		}
	}

	verb := "updating"
	if downgrade {
		verb = "rolling back"
	}

	if len(breaking) == 0 {
		fmt.Fprintf(w, "bitwing: %s %d commit%s: %d features, %d fixes\n",
			verb, len(changes), plural(len(changes)), feats, fixes)
		return true, nil
	}

	printBreaking(w, dir, from, dest, breaking, downgrade)

	refuse := fmt.Errorf("%s includes %d breaking change%s; re-run with --yes to apply unattended",
		verb, len(breaking), plural(len(breaking)))
	switch updateGate(true, yes, isTTY(os.Stdin)) {
	case actionProceed:
		return true, nil
	case actionPrompt:
		// safety: EOF at the prompt is an unattended run, not a "no".
		answer, asked := promptYesNo(w, "Proceed? [y/N] ")
		if !asked {
			return false, refuse
		}
		return answer, nil
	default:
		return false, refuse
	}
}

func printBreaking(w io.Writer, dir, from, dest string, breaking []staleness.Change, downgrade bool) {
	head := fmt.Sprintf("bitwing: %d breaking change%s", len(breaking), plural(len(breaking)))
	if downgrade {
		head += " would be rolled back"
	}
	fmt.Fprintln(w, head+":")
	for _, c := range breaking {
		fmt.Fprintf(w, "  %s %s\n", shortRev(c.Hash), c.Subject)
		if c.BreakingBody != "" {
			fmt.Fprintf(w, "      BREAKING CHANGE: %s\n", c.BreakingBody)
		}
	}
	if lines := changelogBreakingLines(dir); len(lines) > 0 {
		fmt.Fprintln(w, "CHANGELOG.md [Unreleased]:")
		for _, l := range lines {
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "docs", "migrations")); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() && entry.Name() != "README.md" && filepath.Ext(entry.Name()) == ".md" {
				fmt.Fprintln(w, "Migration guides: docs/migrations/")
				break
			}
		}
	}
	if url := staleness.CompareURL(dir, from, dest); url != "" {
		fmt.Fprintln(w, "Compare: "+url)
	}
}

// changelogBreakingLines returns the `(Breaking)`-tagged bullets from the
// [Unreleased] section of dir/CHANGELOG.md. Only list items count: prose and
// fenced code that merely mention the marker are not entries.
func changelogBreakingLines(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, "CHANGELOG.md"))
	if err != nil {
		return nil
	}
	var lines []string
	inUnreleased := false
	inFence := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(line, "## ") {
			inUnreleased = strings.Contains(strings.ToLower(line), "[unreleased]")
			continue
		}
		if inUnreleased && isBullet(trimmed) && strings.Contains(trimmed, "(Breaking)") {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func isBullet(trimmed string) bool {
	return strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ")
}

// addBuildCheckout clones the local object store into a disposable standalone
// checkout at rev. A linked worktree is not enough: Go omits VCS build metadata
// there, and a real .git directory preserves the exact original identity.
func addBuildCheckout(dir, rev string) (string, func(), error) {
	tmp, err := os.MkdirTemp("", "bitwing-build-")
	if err != nil {
		return "", nil, err
	}
	checkout := filepath.Join(tmp, "src")
	clone := exec.Command("git", "clone", "--quiet", "--no-checkout", "--local", "--", dir, checkout)
	clone.Env = env.CleanGitEnviron()
	if err := clone.Run(); err != nil {
		_ = os.RemoveAll(tmp)
		return "", nil, fmt.Errorf("git clone for %s: %w", shortRev(rev), err)
	}
	if err := gitRun(checkout, "checkout", "--detach", "--quiet", rev); err != nil {
		_ = os.RemoveAll(tmp)
		return "", nil, fmt.Errorf("git checkout %s: %w", shortRev(rev), err)
	}
	return checkout, func() { _ = os.RemoveAll(tmp) }, nil
}

// pullFastForward fetches origin and fast-forwards the checkout's current
// branch. Best-effort: a failure keeps the current HEAD, because update never
// force-moves a checkout.
func pullFastForward(w io.Writer, dir string) {
	if err := gitRun(dir, "fetch", "--quiet"); err != nil {
		fmt.Fprintf(w, "bitwing: git fetch failed (%v); using current HEAD\n", err)
		return
	}
	if err := gitRun(dir, "merge", "--ff-only", "--quiet", "@{u}"); err != nil {
		fmt.Fprintln(w, "bitwing: cannot fast-forward; using current HEAD")
	}
}

// topUpConfig adds keys the new build expects to the on-disk config file. It
// never fails the update: a config that cannot be topped up is reported.
func topUpConfig(w io.Writer, sourceDir string) {
	if res, err := bitwingconfig.InitFile(false, sourceDir); err != nil {
		fmt.Fprintf(w, "bitwing: config migration skipped (%v)\n", err)
	} else if len(res.AddedKeys) > 0 {
		fmt.Fprintf(w, "bitwing: config.yaml added %s\n", strings.Join(res.AddedKeys, ", "))
	}
}

func gitRun(dir string, args ...string) error {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env.CleanGitEnviron()
	return cmd.Run()
}

// promptYesNo reads one line from stdin. asked is false when nothing could be
// read, which distinguishes a real "no" from an unattended run.
func promptYesNo(w io.Writer, msg string) (answer, asked bool) {
	fmt.Fprint(w, msg)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, true
	}
	return false, true
}

func isTTY(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

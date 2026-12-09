// Package staleness compares the running binary's build commit against a local checkout
// and nudges when it has fallen behind. Detection only: it never rebuilds or pulls.
package staleness

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// Check returns a one-line nudge when the binary built from binaryRev has fallen behind
// the checkout at dir, or "". It never errors: staleness must not affect the user's command.
func Check(tool, dir, binaryRev string, dirty bool) string {
	return check(tool, dir, binaryRev, dirty, gitBehind)
}

type aheadBy func(dir, binaryRev string) (head string, behind int, err error)

func check(tool, dir, binaryRev string, dirty bool, ahead aheadBy) string {
	if dir == "" || binaryRev == "" || dirty {
		return ""
	}
	head, behind, err := ahead(dir, binaryRev)
	// safety: behind <= 0 also covers a binary ahead of the checkout and an unresolvable count.
	if err != nil || behind <= 0 {
		return ""
	}
	return Message(tool, dir, binaryRev, head, behind)
}

func Message(tool, dir, binaryRev, head string, behind int) string {
	unit := "commits"
	if behind == 1 {
		unit = "commit"
	}
	return fmt.Sprintf("%s: binary is %d %s behind %s (%s → %s) -- run: %s update",
		tool, behind, unit, dir, short(binaryRev), short(head), tool)
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

// A count that cannot be computed (binaryRev not in the checkout) is reported as 0.
func gitBehind(dir, binaryRev string) (head string, behind int, err error) {
	head, err = gitOut(dir, "rev-parse", "HEAD")
	if err != nil {
		return "", 0, err
	}
	count, err := gitOut(dir, "rev-list", "--count", binaryRev+"..HEAD")
	if err != nil {
		return head, 0, nil
	}
	n, err := strconv.Atoi(count)
	if err != nil {
		return head, 0, nil
	}
	return head, n, nil
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

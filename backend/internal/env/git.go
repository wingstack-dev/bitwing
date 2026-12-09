package env

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/sandboxproxy"
)

var gitBindingEnvVars = []string{
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_PREFIX",
	"GIT_COMMON_DIR",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE",
	"GIT_QUARANTINE_PATH",
}

func CleanGitEnviron(extra ...string) []string {
	ambient := os.Environ()
	out := make([]string, 0, len(ambient)+len(extra))
	for _, kv := range ambient {
		drop := false
		for _, name := range gitBindingEnvVars {
			if strings.HasPrefix(kv, name+"=") {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, kv)
		}
	}
	return append(out, extra...)
}

func git(repoPath string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", repoPath}, args...)...)
	cmd.Env = CleanGitEnviron()
	out, err := cmd.CombinedOutput()
	if err != nil {
		wrapped := fmt.Errorf("git %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		return "", sandboxproxy.Explain(wrapped, string(out))
	}
	return strings.TrimSpace(string(out)), nil
}

type DiffStat struct {
	ChangedLines int
	ChangedFiles int
}

func StagedDiffStat(repoPath string) (DiffStat, error) {
	out, err := git(repoPath, "diff", "--cached", "--numstat")
	if err != nil {
		return DiffStat{}, err
	}
	var stat DiffStat
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, "\t", 3)
		if len(fields) < 3 {
			continue
		}
		stat.ChangedFiles++
		if n, err := strconv.Atoi(fields[0]); err == nil {
			stat.ChangedLines += n
		}
		if n, err := strconv.Atoi(fields[1]); err == nil {
			stat.ChangedLines += n
		}
	}
	return stat, nil
}

package staleness

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

type changesRepo struct {
	t   *testing.T
	dir string
}

func newChangesRepo(t *testing.T) *changesRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	r := &changesRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	return r
}

func (r *changesRepo) git(args ...string) string {
	r.t.Helper()
	base := []string{
		"-C", r.dir,
		"-c", "user.name=t", "-c", "user.email=t@t",
		"-c", "commit.gpgsign=false",
	}
	out, err := exec.Command("git", append(base, args...)...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (r *changesRepo) commit(name, subject, body string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(subject), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "-A")
	msg := subject
	if body != "" {
		msg += "\n\n" + body
	}
	r.git("commit", "-q", "-m", msg)
	return r.head()
}

func (r *changesRepo) head() string {
	return trimGit(r.git("rev-parse", "HEAD"))
}

func trimGit(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func TestChangesClassifiesConventionalCommits(t *testing.T) {
	r := newChangesRepo(t)
	from := r.commit("a", "chore: seed", "")
	r.commit("b", "feat(update): smart update range", "")
	r.commit("c", "fix: parse compare URL", "")
	r.commit("d", "feat!: drop previous config field", "")
	to := r.commit("e", "refactor(config): rename source_dir",
		"BREAKING CHANGE: config field source_dir is now checkout_dir")

	changes, err := Changes(r.dir, from, to)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(changes) != 4 {
		t.Fatalf("expected 4 commits in range, got %d: %+v", len(changes), changes)
	}

	byType := map[string]Change{}
	for _, c := range changes {
		byType[c.Subject] = c
	}

	feat := byType["feat(update): smart update range"]
	if feat.Type != "feat" || feat.Breaking {
		t.Errorf("feat misclassified: %+v", feat)
	}
	fix := byType["fix: parse compare URL"]
	if fix.Type != "fix" || fix.Breaking {
		t.Errorf("fix misclassified: %+v", fix)
	}
	bang := byType["feat!: drop previous config field"]
	if bang.Type != "feat" || !bang.Breaking {
		t.Errorf("feat! not marked breaking: %+v", bang)
	}
	footer := byType["refactor(config): rename source_dir"]
	if footer.Type != "refactor" || !footer.Breaking {
		t.Errorf("BREAKING CHANGE footer not detected: %+v", footer)
	}
	if footer.BreakingBody != "config field source_dir is now checkout_dir" {
		t.Errorf("breaking body not captured: %q", footer.BreakingBody)
	}
}

func TestChangesEmptyRange(t *testing.T) {
	r := newChangesRepo(t)
	head := r.commit("a", "feat: one", "")
	changes, err := Changes(r.dir, head, head)
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	if len(changes) != 0 {
		t.Fatalf("expected empty range, got %d", len(changes))
	}
}

func TestChangesUnknownFromErrors(t *testing.T) {
	r := newChangesRepo(t)
	head := r.commit("a", "feat: one", "")
	if _, err := Changes(r.dir, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", head); err == nil {
		t.Fatal("expected error for a from-commit the checkout doesn't contain")
	}
}

func TestCompareURLFromGitHubRemote(t *testing.T) {
	r := newChangesRepo(t)
	r.git("remote", "add", "origin", "git@github.com:wingstack-dev/bitwing.git")
	got := CompareURL(r.dir, "aaaa", "bbbb")
	want := "https://github.com/wingstack-dev/bitwing/compare/aaaa...bbbb"
	if got != want {
		t.Fatalf("CompareURL = %q, want %q", got, want)
	}
}

func TestCompareURLNoRemote(t *testing.T) {
	r := newChangesRepo(t)
	if got := CompareURL(r.dir, "aaaa", "bbbb"); got != "" {
		t.Fatalf("expected empty compare URL with no remote, got %q", got)
	}
}

func TestRemoteToHTTPS(t *testing.T) {
	cases := map[string]string{
		"git@github.com:owner/repo.git":       "https://github.com/owner/repo",
		"https://github.com/owner/repo.git":   "https://github.com/owner/repo",
		"https://github.com/owner/repo":       "https://github.com/owner/repo",
		"ssh://git@github.com/owner/repo.git": "https://github.com/owner/repo",
		"/local/path/repo":                    "",
		"":                                    "",
	}
	for in, want := range cases {
		if got := remoteToHTTPS(in); got != want {
			t.Errorf("remoteToHTTPS(%q) = %q, want %q", in, got, want)
		}
	}
}

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type frontendRepo struct {
	t        *testing.T
	root     string
	frontend string
	pnpmLog  string
	shimBin  string
}

// newFrontendRepo copies the repo's build script into a temp checkout with a pnpm shim on
// PATH. The shim writes only BUILD_ID and static/chunks, so the script's own cleanup is what is under test.
func newFrontendRepo(t *testing.T) *frontendRepo {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not on PATH")
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "..", buildFrontendScript))
	if err != nil {
		t.Skipf("%s not found: %v", buildFrontendScript, err)
	}

	r := &frontendRepo{t: t, root: t.TempDir()}
	r.frontend = filepath.Join(r.root, "frontend")
	r.pnpmLog = filepath.Join(r.root, "pnpm.log")
	r.shimBin = filepath.Join(r.root, "shim")

	r.write(filepath.Join(r.root, buildFrontendScript), string(script))
	for _, name := range []string{"package.json", "pnpm-lock.yaml", "next.config.ts", "tsconfig.json", "middleware.ts"} {
		r.write(filepath.Join(r.frontend, name), "{}\n")
	}
	r.write(filepath.Join(r.frontend, "app", "page.tsx"), "export default function Page() {}\n")
	// safety: node_modules has to outlive the lockfile or the script reinstalls first.
	nextBin := filepath.Join(r.frontend, "node_modules", ".bin", "next")
	r.write(nextBin, "#!/usr/bin/env bash\n")
	if err := os.Chmod(nextBin, 0o755); err != nil {
		t.Fatal(err)
	}

	shim := "#!/usr/bin/env bash\n" +
		"echo \"$*\" >>" + r.pnpmLog + "\n" +
		"if [[ \"$*\" == *\"run build\"* ]]; then\n" +
		"  mkdir -p " + filepath.Join(r.frontend, ".next", "static", "chunks") + "\n" +
		"  echo built >" + filepath.Join(r.frontend, ".next", "BUILD_ID") + "\n" +
		"fi\n"
	r.write(filepath.Join(r.shimBin, "pnpm"), shim)
	if err := os.Chmod(filepath.Join(r.shimBin, "pnpm"), 0o755); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *frontendRepo) write(path, content string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *frontendRepo) productionBuild(apiBase string) {
	r.t.Helper()
	next := filepath.Join(r.frontend, ".next")
	r.write(filepath.Join(next, "static", "chunks", "main.js"), "//\n")
	r.write(filepath.Join(next, "BUILD_ID"), "zXleJcN\n")
	r.write(filepath.Join(next, "BITWING_API_BASE"), apiBase+"\n")
}

// Everything else stays as the production build left it: the shape that broke the dashboard.
func (r *frontendRepo) developmentAssets() {
	r.t.Helper()
	r.write(filepath.Join(r.frontend, ".next", "static", "development", "_buildManifest.js"), "//\n")
}

func (r *frontendRepo) run(apiBase string) string {
	r.t.Helper()
	cmd := exec.Command("bash", filepath.Join(r.root, buildFrontendScript))
	cmd.Dir = r.root
	cmd.Env = frontendBuildEnv(r.shimBin, apiBase)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("build-frontend.sh: %v\n%s", err, out)
	}
	return string(out)
}

func (r *frontendRepo) pnpmRanBuild() bool {
	r.t.Helper()
	data, err := os.ReadFile(r.pnpmLog)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Contains(string(data), "run build")
}

func (r *frontendRepo) pnpmRanInstall() bool {
	r.t.Helper()
	data, err := os.ReadFile(r.pnpmLog)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Contains(string(data), "install")
}

// Inherited entries are dropped rather than shadowed, or the script's own default decides the case.
func frontendBuildEnv(shimBin, apiBase string) []string {
	env := []string{
		"PATH=" + shimBin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"NEXT_PUBLIC_API_BASE_URL=" + apiBase,
	}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "NEXT_PUBLIC_API_BASE_URL=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func TestBuildFrontendSkipsACurrentProductionBuild(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	out := r.run("http://127.0.0.1:3201")
	if !strings.Contains(out, "production build is current") {
		t.Errorf("output = %q, want the skip", out)
	}
	if r.pnpmRanBuild() {
		t.Error("a current production build must not be rebuilt")
	}
}

func TestBuildFrontendInstallsWhenNodeModulesIsIncomplete(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	if err := os.Remove(filepath.Join(r.frontend, "node_modules", ".bin", "next")); err != nil {
		t.Fatal(err)
	}
	r.run("http://127.0.0.1:3201")
	if !r.pnpmRanInstall() {
		t.Error("an incomplete node_modules must reinstall dependencies")
	}
}

func TestBuildFrontendCanonicalizesASymlinkedCheckoutBeforeTheInstall(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	if err := os.Remove(filepath.Join(r.frontend, "node_modules", ".bin", "next")); err != nil {
		t.Fatal(err)
	}

	aliasParent := t.TempDir()
	aliasRoot := filepath.Join(aliasParent, "logical-repo")
	if err := os.Symlink(r.root, aliasRoot); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	cmd := exec.Command("bash", filepath.Join(aliasRoot, buildFrontendScript))
	cmd.Dir = r.root
	cmd.Env = frontendBuildEnv(r.shimBin, "http://127.0.0.1:3201")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build-frontend.sh through symlink: %v\n%s", err, out)
	}
	log, err := os.ReadFile(r.pnpmLog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(log), aliasRoot) {
		t.Fatalf("pnpm received logical checkout path %q: %s", aliasRoot, log)
	}
	if !strings.Contains(string(log), r.frontend) {
		t.Fatalf("pnpm did not receive physical frontend path %q: %s", r.frontend, log)
	}
}

func TestBuildFrontendRebuildsWhenTheTreeHoldsDevelopmentAssets(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	r.developmentAssets()
	out := r.run("http://127.0.0.1:3201")
	if !r.pnpmRanBuild() {
		t.Fatalf("a development tree must be rebuilt, not served:\n%s", out)
	}
	if !strings.Contains(out, "development tree") {
		t.Errorf("output = %q, want it to name why it rebuilt", out)
	}
	if _, err := os.Stat(filepath.Join(r.frontend, ".next", "static", "development")); err == nil {
		t.Error("the development chunks survived the rebuild")
	}
}

func TestBuildFrontendStopsRebuildingOnceTheDevelopmentAssetsAreGone(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	r.developmentAssets()
	r.run("http://127.0.0.1:3201")

	if err := os.Remove(r.pnpmLog); err != nil {
		t.Fatal(err)
	}
	out := r.run("http://127.0.0.1:3201")
	if !strings.Contains(out, "production build is current") {
		t.Errorf("second run = %q, want the skip", out)
	}
	if r.pnpmRanBuild() {
		t.Error("the repaired build must not be rebuilt again")
	}
}

func TestBuildFrontendRebuildsWhenTheBuiltAPIBaseDiffers(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	r.run("http://127.0.0.1:9999")
	if !r.pnpmRanBuild() {
		t.Error("a bundle built for another API address must be rebuilt")
	}
}

func TestBuildFrontendRebuildsWhenASourceIsNewerThanTheBuild(t *testing.T) {
	r := newFrontendRepo(t)
	r.productionBuild("http://127.0.0.1:3201")
	page := filepath.Join(r.frontend, "app", "page.tsx")
	r.write(page, "export default function Page() { return null }\n")
	// hack: Linux mtimes tick coarsely, so a same-tick write is not newer.
	edited := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(page, edited, edited); err != nil {
		t.Fatal(err)
	}
	r.run("http://127.0.0.1:3201")
	if !r.pnpmRanBuild() {
		t.Error("a source edited after the build must be rebuilt")
	}
}

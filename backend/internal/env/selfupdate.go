package env

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
)

func SourceDir() (string, error) {
	if dir := os.Getenv("BITWING_SRC"); dir != "" {
		return dir, nil
	}
	dir, err := bitwingconfig.ReadSourceDir()
	if err != nil {
		return "", fmt.Errorf("read source_dir: %w", err)
	}
	if dir == "" {
		dir = CheckoutSourceDir()
	}
	if dir == "" {
		return "", errors.New("no Bitwing source checkout configured. Set BITWING_SRC or source_dir in ~/.bitwing/config.yaml")
	}
	return dir, nil
}

// IsBitwingCheckout reports whether dir contains the Bitwing command source.
func IsBitwingCheckout(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "backend", "cmd", "bitwing", "main.go"))
	return err == nil && info.Mode().IsRegular()
}

// CheckoutSourceDir finds a Bitwing source tree enclosing the current directory.
func CheckoutSourceDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if IsBitwingCheckout(dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// GoInstallBitwingAt uses the ordinary installer with an already selected destination.
func GoInstallBitwingAt(repoPath, binDir string) error {
	if !filepath.IsAbs(binDir) {
		return fmt.Errorf("native install directory must be absolute")
	}
	return withBitwingInstallLock(func() error {
		install := exec.Command("go", "install", "./cmd/bitwing")
		install.Dir = filepath.Join(repoPath, "backend")
		install.Env = pinnedGoBinEnvironment(binDir)
		if out, err := install.CombinedOutput(); err != nil {
			return fmt.Errorf("%w\n%s", err, strings.TrimSpace(string(out)))
		}
		return buildFrontend(repoPath)
	})
}

// GoInstallBitwingToAt retains the selected destination across a temporary checkout.
func GoInstallBitwingToAt(repoPath, frontendRepo, expectedRevision, binDir string) error {
	if !filepath.IsAbs(binDir) {
		return fmt.Errorf("native install directory must be absolute")
	}
	return withBitwingInstallLock(func() (retErr error) {
		binary, installedBin, cleanup, err := stageBitwingBinaryAt(repoPath, expectedRevision, binDir)
		if err != nil {
			return err
		}
		defer cleanup()
		if err := buildFrontend(repoPath); err != nil {
			return err
		}

		builtUI := filepath.Join(repoPath, "frontend", ".next")
		if _, err := os.Stat(filepath.Join(builtUI, "BUILD_ID")); err != nil {
			return fmt.Errorf("frontend candidate has no completed .next/BUILD_ID: %w", err)
		}
		liveUI := filepath.Join(frontendRepo, "frontend", ".next")
		uiStage, err := os.MkdirTemp(filepath.Dir(liveUI), ".next-candidate-")
		if err != nil {
			return fmt.Errorf("stage frontend assets: %w", err)
		}
		defer func() { retErr = errors.Join(retErr, os.RemoveAll(uiStage)) }()
		if err := os.CopyFS(uiStage, os.DirFS(builtUI)); err != nil {
			return fmt.Errorf("stage frontend assets: %w", err)
		}
		return promoteBitwingCandidate(binary, installedBin, uiStage, liveUI)
	})
}

func stageBitwingBinaryAt(repoPath, expectedRevision, binDir string) (binary, installed string, cleanup func(), err error) {
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", "", nil, fmt.Errorf("prepare GOBIN %s: %w", binDir, err)
	}
	binStage, err := os.MkdirTemp(binDir, ".bitwing-candidate-")
	if err != nil {
		return "", "", nil, fmt.Errorf("stage bitwing binary: %w", err)
	}
	cleanup = func() { _ = os.RemoveAll(binStage) }
	binary = filepath.Join(binStage, "bitwing")
	installed = filepath.Join(binDir, "bitwing")

	build := exec.Command("go", "build", "-buildvcs=true", "-o", binary, "./cmd/bitwing")
	build.Dir = filepath.Join(repoPath, "backend")
	build.Env = pinnedGoBinEnvironment(binDir)
	if out, buildErr := build.CombinedOutput(); buildErr != nil {
		cleanup()
		return "", "", nil, fmt.Errorf("build bitwing candidate: %w\n%s", buildErr, strings.TrimSpace(string(out)))
	}
	if err := validateCandidateRevision(binary, expectedRevision); err != nil {
		cleanup()
		return "", "", nil, err
	}
	return binary, installed, cleanup, nil
}

func goBinDir() (string, error) { return goBinDirAt("") }

func goBinDirAt(dir string) (string, error) {
	valid := func(path string) (string, error) {
		if !filepath.IsAbs(path) {
			return "", fmt.Errorf("native install directory must be absolute")
		}
		return path, nil
	}
	if path := os.Getenv("GOBIN"); path != "" {
		return valid(path)
	}
	command := exec.Command("go", "env", "GOBIN", "GOPATH")
	command.Dir = dir
	command.Env = CleanGitEnviron()
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("resolve native install destination: %w", err)
	}
	fields := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	if len(fields) != 2 {
		return "", errors.New("native install destination output is unavailable")
	}
	if fields[0] != "" {
		return valid(fields[0])
	}
	paths := filepath.SplitList(fields[1])
	if len(paths) == 0 || !filepath.IsAbs(paths[0]) {
		return "", errors.New("native GOPATH must be absolute")
	}
	return valid(filepath.Join(paths[0], "bin"))
}

func pinnedGoBinEnvironment(binDir string) []string {
	var result []string
	for _, entry := range CleanGitEnviron() {
		if !strings.HasPrefix(entry, "GOBIN=") {
			result = append(result, entry)
		}
	}
	return append(result, "GOBIN="+binDir)
}

func validateCandidateRevision(binary, want string) error {
	out, err := exec.Command(binary, "version", "-o", "json").CombinedOutput()
	if err != nil {
		return fmt.Errorf("run candidate version check: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	var report struct {
		VCSRevision string `json:"vcs_revision"`
	}
	if err := json.Unmarshal(out, &report); err != nil {
		return fmt.Errorf("read candidate build identity: %w", err)
	}
	if report.VCSRevision != want {
		return fmt.Errorf("candidate build identity is %q, want %q", report.VCSRevision, want)
	}
	return nil
}

type promotionFS struct {
	stat      func(string) (os.FileInfo, error)
	rename    func(string, string) error
	remove    func(string) error
	removeAll func(string) error
}

var osPromotionFS = promotionFS{
	stat:      os.Stat,
	rename:    os.Rename,
	remove:    os.Remove,
	removeAll: os.RemoveAll,
}

func promoteBitwingCandidate(binary, installedBin, frontend, installedUI string) error {
	return promoteBitwingCandidateFS(binary, installedBin, frontend, installedUI, osPromotionFS)
}

func promoteBitwingCandidateFS(binary, installedBin, frontend, installedUI string, fs promotionFS) error {
	var uiBackup, binBackup string
	rollbackUI := func() error {
		if uiBackup == "" {
			if err := fs.removeAll(installedUI); err != nil {
				return fmt.Errorf("remove promoted frontend %s: %w", installedUI, err)
			}
			return nil
		}
		if err := fs.removeAll(installedUI); err != nil {
			return fmt.Errorf("prepare frontend restore from %s: %w", uiBackup, err)
		}
		if err := fs.rename(uiBackup, installedUI); err != nil {
			return fmt.Errorf("restore installed frontend from recovery backup %s: %w", uiBackup, err)
		}
		return nil
	}
	if frontend != "" {
		uiBackup = installedUI + ".previous"
		if _, err := fs.stat(uiBackup); err == nil {
			return fmt.Errorf("frontend recovery backup already exists at %s; refusing to overwrite it", uiBackup)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect frontend recovery backup %s: %w", uiBackup, err)
		}
		if _, err := fs.stat(installedUI); err == nil {
			if err := fs.rename(installedUI, uiBackup); err != nil {
				return fmt.Errorf("backup installed frontend: %w", err)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect installed frontend: %w", err)
		} else {
			uiBackup = ""
		}
		if err := fs.rename(frontend, installedUI); err != nil {
			return errors.Join(fmt.Errorf("install frontend candidate: %w", err), rollbackUI())
		}
	}

	binBackup = installedBin + ".previous"
	if _, err := fs.stat(binBackup); err == nil {
		return errors.Join(fmt.Errorf("binary recovery backup already exists at %s; refusing to overwrite it", binBackup), rollbackUI())
	} else if !os.IsNotExist(err) {
		return errors.Join(fmt.Errorf("inspect binary recovery backup %s: %w", binBackup, err), rollbackUI())
	}
	if _, err := fs.stat(installedBin); err == nil {
		if err := fs.rename(installedBin, binBackup); err != nil {
			return errors.Join(fmt.Errorf("backup installed binary: %w", err), rollbackUI())
		}
	} else if !os.IsNotExist(err) {
		return errors.Join(fmt.Errorf("inspect installed binary: %w", err), rollbackUI())
	} else {
		binBackup = ""
	}
	if err := fs.rename(binary, installedBin); err != nil {
		var restoreBin error
		if binBackup != "" {
			if restoreErr := fs.rename(binBackup, installedBin); restoreErr != nil {
				restoreBin = fmt.Errorf("restore installed binary from recovery backup %s: %w", binBackup, restoreErr)
			}
		}
		return errors.Join(fmt.Errorf("install bitwing candidate: %w", err), restoreBin, rollbackUI())
	}
	var cleanupErrors []error
	if binBackup != "" {
		if err := fs.remove(binBackup); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("remove binary recovery backup %s: %w", binBackup, err))
		}
	}
	if uiBackup != "" {
		if err := fs.removeAll(uiBackup); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("remove frontend recovery backup %s: %w", uiBackup, err))
		}
	}
	return errors.Join(cleanupErrors...)
}

const buildFrontendScript = "bin/build-frontend.sh"

func buildFrontend(repoPath string) error {
	script := filepath.Join(repoPath, buildFrontendScript)
	if _, err := os.Stat(script); err != nil {
		return nil
	}
	build := exec.Command("bash", script)
	build.Dir = repoPath
	build.Env = CleanGitEnviron()
	if out, err := build.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", buildFrontendScript, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// InstalledBitwingPath resolves the native install destination without writing it.
func InstalledBitwingPath(source string) (string, error) {
	dir, err := goBinDirAt(filepath.Join(source, "backend"))
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(dir, "bitwing"))
}

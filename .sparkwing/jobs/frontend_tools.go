package jobs

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

const (
	nodeVersion = "22.23.1"
	pnpmVersion = "10.32.1"
)

var nodeArchives = map[string]string{
	"linux-x64":    "7a8cb04b4a1df4eaf432125324b81b29a088e73570a23259a8de1c65d07fc129",
	"linux-arm64":  "543fa39e57d4c07855939459a323f4deb9a79dd1bb45e6e99458b0f2de10db8d",
	"darwin-x64":   "b8da981b8a0b1241b70249204916da76c63573ddf5814dbd2d1e41069105cb81",
	"darwin-arm64": "ef28d8fab2c0e4314522d4bb1b7173270aa3937e93b92cb7de79c112ac1fa953",
}

func frontendToolRelativeDir() string {
	return filepath.Join(".sparkwing", ".tools", "node-"+nodeVersion+"-pnpm-"+pnpmVersion)
}

func frontendToolDir() string {
	root := sparkwing.WorkDir()
	if root == "" {
		root, _ = os.Getwd()
	}
	return filepath.Join(root, frontendToolRelativeDir())
}

func frontendPath() string {
	root := frontendToolDir()
	return filepath.Join(root, "node", "bin") + string(os.PathListSeparator) +
		filepath.Join(root, "pnpm", "bin") + string(os.PathListSeparator) + os.Getenv("PATH")
}

func prepareFrontend(ctx context.Context) error {
	root := frontendToolDir()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, ".install.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if err := ensureNode(ctx, root); err != nil {
		return err
	}
	if err := ensurePnpm(ctx, root); err != nil {
		return err
	}
	return ensureFrontendDependencies(ctx, root)
}

func ensureNode(ctx context.Context, root string) (retErr error) {
	binary := filepath.Join(root, "node", "bin", "node")
	if _, err := os.Stat(binary); err == nil {
		return nil
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	platform := runtime.GOOS + "-" + arch
	want, ok := nodeArchives[platform]
	if !ok {
		return fmt.Errorf("node %s has no pinned archive for %s", nodeVersion, platform)
	}
	name := fmt.Sprintf("node-v%s-%s.tar.gz", nodeVersion, platform)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://nodejs.org/dist/v"+nodeVersion+"/"+name, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", name, resp.Status)
	}
	archive, err := os.CreateTemp(root, "node-*.tar.gz")
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, os.Remove(archive.Name())) }()
	defer archive.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(archive, hash), resp.Body); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != want {
		return fmt.Errorf("node %s archive checksum mismatch", nodeVersion)
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, gz.Close()) }()
	dest, err := os.MkdirTemp(root, "node-extract-")
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, os.RemoveAll(dest)) }()
	reader := tar.NewReader(gz)
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		parts := strings.SplitN(h.Name, "/", 2)
		if len(parts) != 2 || parts[1] == "" {
			continue
		}
		rel := filepath.Clean(parts[1])
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("invalid Node archive path %q", h.Name)
		}
		path := filepath.Join(dest, rel)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(h.Mode)&0o777)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(file, reader)
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(h.Linkname, path); err != nil {
				return err
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "bin", "node")); err != nil {
		return fmt.Errorf("node archive has no executable: %w", err)
	}
	return os.Rename(dest, filepath.Join(root, "node"))
}

func ensurePnpm(ctx context.Context, root string) error {
	if _, err := os.Stat(filepath.Join(root, "pnpm", "bin", "pnpm")); err == nil {
		return nil
	}
	_, err := sparkwing.Bash(ctx, "npm install --global --prefix pnpm pnpm@"+pnpmVersion+" --no-audit --no-fund").
		Dir(root).Env("PATH", frontendPath()).Run()
	return err
}

func ensureFrontendDependencies(ctx context.Context, root string) error {
	checkout := sparkwing.WorkDir()
	if checkout == "" {
		var err error
		checkout, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	frontend := filepath.Join(checkout, "frontend")
	h := sha256.New()
	current := true
	modules, modulesErr := os.Stat(filepath.Join(frontend, "node_modules"))
	if modulesErr != nil {
		current = false
	}
	for _, name := range []string{"pnpm-lock.yaml", "package.json", "pnpm-workspace.yaml"} {
		path := filepath.Join(frontend, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		h.Write(data)
		if info, err := os.Stat(path); err != nil || !current || info.ModTime().After(modules.ModTime()) {
			current = false
		}
	}
	stamp := hex.EncodeToString(h.Sum(nil))
	marker := filepath.Join(frontend, "node_modules", ".sparkwing-lock-hash")
	compiler := filepath.Join(frontend, "node_modules", "typescript", "bin", "tsc")
	if _, err := os.Stat(compiler); err == nil {
		if data, err := os.ReadFile(marker); err == nil && string(data) == stamp {
			return nil
		}
		if current {
			return os.WriteFile(marker, []byte(stamp), 0o644)
		}
	}
	if _, err := sparkwing.Bash(ctx, "pnpm --dir frontend install --frozen-lockfile --prefer-offline").
		Env("PATH", frontendPath()).Env("CI", "true").Run(); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte(stamp), 0o644)
}

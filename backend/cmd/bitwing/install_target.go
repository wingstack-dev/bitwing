package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type updateTarget struct {
	Identity buildIdentity
	Missing  bool
	Reason   string
}

func readOnlyInstallTarget() updateTarget {
	path, reason := readOnlyInstallPath()
	target := updateTarget{Identity: buildIdentity{Path: path}, Reason: reason}
	if reason != "" {
		return target
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		target.Missing = true
		return target
	} else if err != nil {
		target.Reason = "install target cannot be inspected"
		return target
	}
	target.Identity, target.Reason = buildIdentityOnDisk(path)
	if target.Identity.Dirty == nil && target.Reason == "" {
		target.Reason = "installed build dirty state is unknown"
	}
	return target
}

func readOnlyInstallPath() (string, string) {
	destination := func(dir string) (string, string) {
		if !filepath.IsAbs(dir) {
			return "", "native install directory is not absolute"
		}
		return filepath.Join(dir, "bitwing"), ""
	}
	if dir := os.Getenv("GOBIN"); dir != "" {
		return destination(dir)
	}
	user := map[string]string{}
	envFile := os.Getenv("GOENV")
	if envFile != "off" {
		if envFile == "" {
			dir, err := os.UserConfigDir()
			if err != nil {
				return "", "Go user configuration location is unknown"
			}
			envFile = filepath.Join(dir, "go", "env")
		}
		if !filepath.IsAbs(envFile) {
			return "", "relative GOENV cannot establish an install destination"
		}
		var err error
		user, err = readGoEnvironment(envFile)
		if err != nil {
			return "", "Go user configuration is unreadable"
		}
	}
	if dir := user["GOBIN"]; dir != "" {
		return destination(dir)
	}
	root := user["GOROOT"]
	if root == "" {
		root = os.Getenv("GOROOT")
	}
	if root == "" {
		goPath, err := exec.LookPath("go")
		if err != nil {
			return "", "Go distribution is unavailable; set GOBIN to name the install target"
		}
		goPath, err = filepath.EvalSymlinks(goPath)
		if err != nil {
			return "", "Go executable location is unavailable"
		}
		info, err := readExecutableMetadata(goPath)
		if err != nil || info.Path != "cmd/go" {
			return "", "Go wrapper distribution is unknown; set GOBIN to name the install target"
		}
		root = filepath.Dir(filepath.Dir(goPath))
		if info, err := os.Stat(filepath.Join(root, "pkg", "tool")); err != nil || !info.IsDir() {
			root = filepath.Dir(root)
			if info, err := os.Stat(filepath.Join(root, "pkg", "tool")); err != nil || !info.IsDir() {
				return "", "Go distribution cannot be inferred; set GOBIN to name the install target"
			}
		}
	}
	if !filepath.IsAbs(root) {
		return "", "relative GOROOT cannot establish an install destination"
	}
	distribution, err := readGoEnvironment(filepath.Join(root, "go.env"))
	if err != nil {
		return "", "Go distribution configuration is unreadable"
	}
	for key, value := range distribution {
		if _, present := user[key]; !present {
			user[key] = value
		}
	}
	if dir := user["GOBIN"]; dir != "" {
		return destination(dir)
	}
	gopath := os.Getenv("GOPATH")
	if gopath == "" {
		gopath = user["GOPATH"]
	}
	if gopath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "default GOPATH is unavailable"
		}
		gopath = filepath.Join(home, "go")
	}
	paths := filepath.SplitList(gopath)
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return "", "native GOPATH is not absolute"
		}
	}
	if len(paths) == 0 || !filepath.IsAbs(paths[0]) {
		return "", "native GOPATH is not absolute"
	}
	return destination(filepath.Join(paths[0], "bin"))
}

func readGoEnvironment(path string) (map[string]string, error) {
	values := map[string]string{}
	resolved, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	body, err := versionModuleBytes(resolved)
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(body), "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		switch key {
		case "GOBIN", "GOPATH", "GOROOT":
			values[key] = value
		}
	}
	return values, nil
}

func targetBuildForComparison(target updateTarget) versionReport {
	return versionReport{Installed: target.Identity.Version, VCSRevision: target.Identity.Revision, Dirty: target.Identity.Dirty == nil || *target.Identity.Dirty, Binary: target.Identity.Path}
}

package jobs

import (
	"context"
	"fmt"
	"path/filepath"

	sw "github.com/sparkwing-dev/sparkwing/sparkwing"
)

// Install builds the bitwing binary and the dashboard's production bundle. The
// dashboard build lives here rather than in the push gate because it needs pnpm,
// which the gate keeps out. Restarting a running daemon onto the new build is
// absent because this pipeline runs from a post-commit hook under the
// install lock, and a daemon spawned from it inherits that lock for its whole
// life, wedging every later install.
type Install struct{ sw.Base }

func (Install) ShortHelp() string { return "install the binary and dashboard" }

func (p Install) Help() string {
	return p.ShortHelp() + ". Optional --gobin selects an absolute private binary destination and its install lock. " +
		"--main-source-root selects an absolute clean main checkout whose HEAD and origin/main match the run SHA after locking. " +
		"Without options, the checked-out main worktree and native Go destination are used, including local main commits ahead of origin/main. " +
		"Frontend outputs stay in the execution checkout. The daemon is not restarted."
}

func (Install) Examples() []sw.Example {
	return []sw.Example{
		{Comment: "Reinstall the bitwing binary after code changes", Command: "sparkwing run install"},
		{Comment: "Install privately on a worker labeled host=desktop", Command: "sparkwing pipeline trigger install --profile cloud --gobin /private/bitwing/bin --main-source-root /verified/bitwing"},
	}
}

func (Install) Plan(_ context.Context, plan *sw.Plan, _ sw.NoInputs, run sw.RunContext) error {
	sha := ""
	if run.Git != nil {
		sha = run.Git.SHA
	}
	sw.Job(plan, run.Pipeline, &InstallJob{RunSHA: sha}).Requires("host=desktop")
	return nil
}

type InstallArgs struct {
	GOBIN          string `flag:"gobin" desc:"Absolute private binary destination (locks this destination)"`
	MainSourceRoot string `flag:"main-source-root" desc:"Absolute clean main checkout matching the run SHA and origin/main"`
}

type InstallJob struct {
	sw.Base
	sw.WithArgs[InstallArgs]
	RunSHA string
}

func (j *InstallJob) Work(w *sw.Work) (*sw.WorkStep, error) {
	sw.Step(w, "go-install", j.goInstall)
	sw.Step(w, "frontend-build", j.frontendBuild)
	return nil, nil
}

func (j *InstallJob) goInstall(ctx context.Context) error {
	args := j.Args(ctx)
	cmd := sw.Exec(ctx, "bash", "bin/install-bitwing.sh", args.MainSourceRoot, j.RunSHA)
	if args.GOBIN != "" {
		if !filepath.IsAbs(args.GOBIN) {
			return fmt.Errorf("--gobin must be absolute")
		}
		cmd.Env("GOBIN", args.GOBIN).Env("BITWING_INSTALL_LOCK_DIR", filepath.Join(args.GOBIN, ".bitwing-install.lock"))
	}
	if _, err := cmd.Run(); err != nil {
		return err
	}
	sw.Info(ctx, "bitwing installed")
	return nil
}

// frontendBuild returns at once when nothing changed, so a backend-only commit
// pays only a stat sweep.
func (*InstallJob) frontendBuild(ctx context.Context) error {
	if _, err := sw.Bash(ctx, "bash bin/build-frontend.sh").Run(); err != nil {
		return err
	}
	sw.Info(ctx, "dashboard assets current")
	return nil
}

func init() {
	sw.Register("Install", func() sw.Pipeline[sw.NoInputs] { return &Install{} })
}

package jobs

import (
	"context"

	sw "github.com/sparkwing-dev/sparkwing/sparkwing"
)

// BackendTest is a sparkwing pipeline. See `sparkwing docs read --topic sdk` for SDK helpers.
type BackendTest struct{ sw.Base }

func (p BackendTest) ShortHelp() string { return "Run backend Go tests" }

func (p BackendTest) Help() string { return p.ShortHelp() }

func (BackendTest) Examples() []sw.Example {
	return []sw.Example{
		{Comment: "Run locally", Command: "sparkwing run backend-test"},
	}
}

func (BackendTest) Plan(ctx context.Context, plan *sw.Plan, _ sw.NoInputs, run sw.RunContext) error {
	sw.Job(plan, run.Pipeline, &BackendTestJob{})
	return nil
}

type BackendTestJob struct{ sw.Base }

func (j *BackendTestJob) Work(w *sw.Work) (*sw.WorkStep, error) {
	sw.Step(w, "run", j.run)
	return nil, nil
}

func (BackendTestJob) run(ctx context.Context) error {
	_, err := sw.Bash(ctx, "go test -p 4 ./...").Dir("backend").Run()
	return err
}

func init() {
	sw.Register("BackendTest", func() sw.Pipeline[sw.NoInputs] { return &BackendTest{} })
}

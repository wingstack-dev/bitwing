package jobs

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/sparkwing-dev/sparkwing/sparkwing"
)

// Backup snapshots the primary ledger on machines that arm its schedule.
type Backup struct{ sparkwing.Base }

func (Backup) ShortHelp() string {
	return "Snapshot the Bitwing ledger when the newest snapshot is a day old"
}

func (Backup) Help() string {
	return "Runs the installed `bitwing backup run --due`, which snapshots the " +
		"ledger, prunes old snapshots and runs the configured upload command " +
		"only when the newest snapshot is at least a day old. The hourly " +
		"schedule arms nothing until a machine runs " +
		"`sparkwing schedules install -C <bitwing checkout> --schedule backup`."
}

func (Backup) Examples() []sparkwing.Example {
	return []sparkwing.Example{
		{Comment: "Snapshot now if one is due", Command: "sparkwing run backup"},
		{Comment: "Arm the hourly schedule on this machine", Command: "sparkwing schedules install --schedule backup"},
	}
}

func (b *Backup) Plan(_ context.Context, plan *sparkwing.Plan, _ sparkwing.NoInputs, rc sparkwing.RunContext) error {
	sparkwing.Job(plan, rc.Pipeline, b)
	return nil
}

func (b *Backup) Work(w *sparkwing.Work) (*sparkwing.WorkStep, error) {
	return sparkwing.Step(w, "backup", runDueBackup), nil
}

// The installed bitwing owns the ledger and upload configuration, so the
// schedule runs it from PATH rather than building this checkout.
func runDueBackup(ctx context.Context) error {
	bin, err := exec.LookPath("bitwing")
	if err != nil {
		return fmt.Errorf("bitwing is not on PATH: %w", err)
	}
	_, err = sparkwing.Exec(ctx, bin, "backup", "run", "--due", "-o", "pretty").Run()
	return err
}

func init() {
	sparkwing.Register("Backup", func() sparkwing.Pipeline[sparkwing.NoInputs] { return &Backup{} })
}

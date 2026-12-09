package main

import (
	"fmt"
	"os"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

type infoReport struct {
	About  string `json:"about"`
	Binary string `json:"binary"`
	DB     string `json:"db"`
	// Ledger is the remote the counts came from; empty when they are this
	// machine's file.
	Ledger  string         `json:"ledger,omitempty"`
	Tickets map[string]int `json:"tickets"`
	Groups  int            `json:"groups"`
	// DueSoon counts open, unsnoozed tickets overdue or due within the
	// inbox's due-soon window.
	DueSoon int `json:"due_soon"`
	// StalledRuns counts in-progress workflow runs with no event for more
	// than the inbox's stalled threshold.
	StalledRuns int        `json:"stalled_runs"`
	NextSteps   []nextStep `json:"next_steps"`
	ForAgents   []string   `json:"for_agents"`
}

type nextStep struct {
	Command string `json:"command"`
	Purpose string `json:"purpose"`
}

const forAgentBlock = `<!-- Ephemeral Bitwing orientation. Ask the installed binary again instead of copying this block into a repository. -->

## Bitwing

Bitwing is the durable work ledger on this machine: tickets, findings, groups,
delivery contracts, recurring chores and their runs. It records work; it does
not own the lead agent or prescribe one universal development path.

### Choose the lightest useful path
A ticket is useful when work needs durable memory, parking, coordination, or a
delivery contract. Immediate work may live in the conversation and Git history.
The collaborating lead agent chooses whether to use a branch, the current
checkout, Xwing isolation, focused checks, independent review, and a release.
Record required decisions or waive them with a reason; do not add ceremony merely
because a command exists.

### Orient
- ` + "`bitwing info -o json`" + ` -- database, work counts, and live next steps
- ` + "`bitwing inbox -o json`" + ` -- decisions, tickets due within a week, and stalled workflow runs awaiting the human
- ` + "`bitwing ticket list -o json`" + ` -- durable work already recorded
- ` + "`bitwing chore due -o json`" + ` -- recurring obligations ready for an external executor
- ` + "`bitwing tools --help`" + ` -- the developer utilities (git, riplace, ports, ...);
  optional helpers, not a required development path

### Repository guidance
Read the repository's README and contributor instructions for setup, testing,
and release policy. Use command help and the embedded manual to discover the
Bitwing interfaces.

### Optional tracked-work tools
- ` + "`bitwing ticket create -t \"...\" -p P1`" + ` -- park or formalize durable work
- ` + "`bitwing ticket evidence -i <id> --kind <kind>`" + ` -- record explicit proof
- ` + "`bitwing ticket status -i <id> -s in_flight`" + ` -- start tracked work and
  snapshot matching repository delivery profiles
- ` + "`bitwing ticket contract show -i <id>`" + ` -- inspect pinned delivery decisions
- ` + "`bitwing ticket contract opt-out -i <id> -r <repo> --reason <why>`" + ` -- record
  why one repository profile does not apply
- ` + "`bitwing ticket list -q <query>`" + ` -- find durable work and knowledge

Use a separate checkout when work needs isolation. Xwing is an optional
environment manager.

### Named checklist workflows
- ` + "`workflow list`" + ` names reusable procedures; ` + "`workflow show --name <name>`" + ` reads one.
- ` + "`workflow start --name <name>`" + ` snapshots a checklist into an independent run.
- ` + "`workflow next --run <id>`" + ` reads the next instruction and blocker.
- ` + "`workflow step --run <id> --step <key> --status done --evidence-file <path>`" + ` records a result.
- ` + "`workflow finish --run <id>`" + ` requires evidence for every required step.
Runs create no tickets or groups. The caller executes the instructions.
Ticket state-machine definitions live under ` + "`ticket workflow`" + `.

### Recurring obligations
- ` + "`bitwing chore due -o json`" + ` -- discover due work without changing it
- ` + "`bitwing chore claim --name <name> -o json`" + ` -- atomically create or resume one
  durable run; a script, Claude, Codex, or another external executor performs it
- ` + "`bitwing chore outcome --run <id> -o json`" + ` -- discover the run's immutable envelope
- ` + "`bitwing chore deliver --file outcome.json -o json`" + ` -- atomically record evidence,
  the configured disposition, terminal state, cadence, and immutable receipt
- ` + "`bitwing chore scheduler run -o json`" + ` -- atomically return at most one due
  immutable contract; records recovery and heartbeat facts but never starts an agent
- ` + "`bitwing chore scheduler fail --run <id> --reason <why> -o json`" + ` -- release
  one failed non-final attempt so Bitwing owns backoff and later retry admission

### Attribution
Set ` + "`BITWING_AGENT=<your-name>`" + ` so comments and activity attribute to you.
Output is JSON when piped; ` + "`-o json`" + ` forces it.
`

// dueSoonSteps leads the next steps only when a due ticket exists, so a quiet
// ledger keeps its usual list.
func dueSoonSteps(n int) []nextStep {
	if n == 0 {
		return nil
	}
	noun := "tickets"
	if n == 1 {
		noun = "ticket"
	}
	return []nextStep{{
		fmt.Sprintf("bitwing ticket list --due-within %d", work.DueSoonWindow),
		fmt.Sprintf("%d %s overdue or due within %d days", n, noun, work.DueSoonWindow),
	}}
}

// stalledRunSteps follows the due-soon step only when a stalled run exists.
func stalledRunSteps(n int) []nextStep {
	if n == 0 {
		return nil
	}
	noun := "workflow runs"
	if n == 1 {
		noun = "workflow run"
	}
	return []nextStep{{
		"bitwing workflow runs -s " + work.ChecklistRunInProgress,
		fmt.Sprintf("%d %s in progress with no event for more than %d days", n, noun, work.StalledRunDays),
	}}
}

func infoCmd() *cli.Command {
	var forAgent bool
	cmd := &cli.Command{
		Use:   "info",
		Short: "Self-describe bitwing and the work database (agent entrypoint)",
		Long: `One command that answers "what is bitwing and what should I run next"
without prior knowledge. Use -o json for structured output; --for-agent
emits ephemeral orientation derived from the installed binary.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if forAgent {
				format, err := cliout.Resolve(cmd)
				if err != nil {
					return err
				}
				return cliout.WriteText(cmd.OutOrStdout(), format, "document", forAgentBlock)
			}
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()

			held, err := l.LedgerInfo(cmd.Context(), ledger.LedgerInfoRequest{})
			if err != nil {
				return err
			}
			counts := held.TicketCounts
			bin, _ := os.Executable()
			report := infoReport{
				About:       "bitwing -- durable tickets, findings, groups, chores, and delivery decisions",
				Binary:      bin,
				DB:          work.DBPath(),
				Ledger:      routedLedgerURL(),
				Tickets:     counts,
				Groups:      held.Groups,
				DueSoon:     held.DueSoon,
				StalledRuns: held.StalledRuns,
				NextSteps: append(append(dueSoonSteps(held.DueSoon), stalledRunSteps(held.StalledRuns)...), []nextStep{
					{"bitwing ticket list", "see open work"},
					{"bitwing ticket create \"<title>\"", "record work when durable tracking helps"},
					{"bitwing chore due", "see recurring obligations ready to run"},
					{"bitwing chore scheduler run", "claim at most one due chore without starting an executor"},
					{"bitwing ticket list -q \"<query>\"", "find durable work and knowledge"},
				}...),
				ForAgents: []string{
					"bitwing info -o json",
					"bitwing ticket list -o json",
					"bitwing chore due -o json",
					"bitwing chore scheduler run -o json",
					"bitwing info --for-agent",
				},
			}
			switch format {
			case cliout.JSON:
				return cliout.EmitJSON(cmd.OutOrStdout(), report)
			case cliout.Plain:
				for _, n := range report.NextSteps {
					fmt.Fprintln(cmd.OutOrStdout(), n.Command)
				}
				return nil
			default:
				out := cmd.OutOrStdout()
				fmt.Fprintln(out, cli.Cyan("bitwing"), "-- durable tickets, findings, groups, chores, and delivery decisions")
				if report.Ledger != "" {
					fmt.Fprintf(out, "\n  ledger: %s\n", report.Ledger)
				} else {
					fmt.Fprintf(out, "\n  db: %s\n", report.DB)
				}
				open := 0
				for st, n := range counts {
					if st != work.StatusDone && st != work.StatusCancelled {
						open += n
					}
				}
				fmt.Fprintf(out, "  tickets: %d open (%d total)   groups: %d\n",
					open, held.TicketTotal, held.Groups)
				fmt.Fprintln(out, "\nNext steps:")
				for _, n := range report.NextSteps {
					fmt.Fprintf(out, "  %-42s %s\n", cli.Green(n.Command), n.Purpose)
				}
				fmt.Fprintf(out, "\nFor AI agents: %s\n", cli.Yellow("bitwing info --for-agent"))
				return nil
			}
		},
	}
	cmd.Flags().BoolVar(&forAgent, "for-agent", false,
		"Emit ephemeral orientation for the current agent run")
	return cmd
}

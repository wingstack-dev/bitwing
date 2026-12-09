package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func workflowCmd() *cli.Command {
	cmd := &cli.Command{Use: "workflow", Short: "Run named checklists without creating tickets or groups", Long: `Workflows are reusable checklists. Start a run, follow its instructions, and
record evidence for each required step. Bitwing records progress; the caller
performs the work. Runs keep the template version they started with.

  bitwing workflow list
  bitwing workflow start --name sample-release --title "Release v0.50.0"
  bitwing workflow next --run WR-1
  bitwing workflow step --run WR-1 --step preflight --status done --evidence "Checks passed"
  bitwing workflow finish --run WR-1

Use ticket workflow for ticket state-machine definitions.`}
	cmd.AddCommand(checklistListCmd(), checklistShowCmd(), checklistPublishCmd(), checklistStartCmd(), checklistRunsCmd(), checklistRunCmd(), checklistNextCmd(), checklistStepCmd(), checklistFinishCmd(), checklistCancelCmd())
	return cmd
}

func checklistListCmd() *cli.Command {
	var query string
	var limit, page int
	cmd := &cli.Command{Use: "list", Short: "List named workflow templates", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if limit < 1 || limit > 200 || page < 1 {
			return fmt.Errorf("--limit must be 1..200 and --page must be positive")
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		listed, err := l.ListChecklists(cmd.Context(), ledger.ListChecklistsRequest{Query: query, Page: page, Limit: limit})
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
		for _, d := range listed.Definitions {
			switch format {
			case cliout.JSON:
				record := struct {
					Name    string `json:"name"`
					Version int    `json:"version"`
					Title   string `json:"title"`
					Steps   int    `json:"steps"`
				}{d.Name, d.Version, d.Title, len(d.Steps)}
				if err := cliout.EmitNDJSON(cmd.OutOrStdout(), []any{record}); err != nil {
					return err
				}
			case cliout.Plain:
				fmt.Fprintln(w, d.Name)
			default:
				fmt.Fprintf(w, "%s\tv%d\t%d steps\t%s\n", d.Name, d.Version, len(d.Steps), d.Title)
			}
		}
		if err := w.Flush(); err != nil {
			return err
		}
		if format == cliout.Pretty && listed.Matched == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No workflows yet. Publish a definition with workflow publish --file workflow.json.")
		}
		if listed.More {
			fmt.Fprintf(cmd.ErrOrStderr(), "More workflows: workflow list --page %d --limit %d\n", page+1, limit)
		}
		return nil
	}
	cmd.Flags().StringVarP(&query, "query", "q", "", cli.Flag(cli.Optional, "Search template names and titles", "", ""))
	cmd.Flags().IntVar(&limit, "limit", 50, cli.Flag(cli.Optional, "Maximum results", "1..200", "50"))
	cmd.Flags().IntVar(&page, "page", 1, cli.Flag(cli.Optional, "Result page", "positive integer", "1"))
	return cmd
}

func checklistShowCmd() *cli.Command {
	var name string
	var version int
	cmd := &cli.Command{Use: "show", Short: "Read a workflow template and its ordered instructions", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("--name is required")
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		shown, err := l.ShowChecklist(cmd.Context(), ledger.ShowChecklistRequest{Name: name, Version: version})
		if err != nil {
			return err
		}
		def := shown.Definition
		if format == cliout.JSON {
			return cliout.EmitNDJSON(cmd.OutOrStdout(), []work.ChecklistDefinition{def})
		}
		if format == cliout.Plain {
			fmt.Fprintln(cmd.OutOrStdout(), def.Name)
			return nil
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s  v%d\n%s\n\n%s\n", def.Name, def.Version, def.Title, def.Instructions)
		for i, step := range def.Steps {
			required := "optional"
			if step.Required {
				required = "required"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "\n%d. %s [%s]  %s\n   %s\n", i+1, step.Title, required, step.Key, step.Instructions)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "\nStart: bitwing workflow start --name %s\n", def.Name)
		return nil
	}
	cmd.Flags().StringVarP(&name, "name", "n", "", cli.Flag(cli.Required, "Workflow name", "", ""))
	cmd.Flags().IntVar(&version, "version", 0, cli.Flag(cli.Optional, "Template version", "non-negative integer", "latest"))
	return cmd
}

func checklistPublishCmd() *cli.Command {
	var path string
	var expected int
	var scaffold bool
	cmd := &cli.Command{Use: "publish", Short: "Publish a new immutable template version from JSON", Long: `Publish a named checklist from a JSON definition. New versions affect future
runs only. Use --expected-version to avoid overwriting a concurrent edit.
Use --scaffold to print an editable definition; --file - reads stdin.`, Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if scaffold {
			def := work.ChecklistDefinition{Name: "release-checklist", Title: "Release checklist", Instructions: "Record the target version and source revision before starting.", Steps: []work.ChecklistStepDefinition{{Key: "preflight", Title: "Check readiness", Instructions: "Run the required checks and record their results.", Required: true}, {Key: "publish", Title: "Publish and verify", Instructions: "Publish the authorized artifacts and record their identity and verification.", Required: true}}}
			if format == cliout.JSON {
				return cliout.EmitNDJSON(cmd.OutOrStdout(), []work.ChecklistDefinition{def})
			}
			raw, err := json.MarshalIndent(def, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(raw))
			return nil
		}
		if path == "" {
			return fmt.Errorf("--file is required; use --scaffold for a definition")
		}
		var raw []byte
		if path == "-" {
			raw, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 102401))
		} else {
			var file *os.File
			file, err = os.Open(path)
			if err == nil {
				defer func() { _ = file.Close() }()
				raw, err = io.ReadAll(io.LimitReader(file, 102401))
			}
		}
		if err != nil {
			return err
		}
		if len(raw) > 102400 {
			return fmt.Errorf("workflow definition exceeds 100 KiB")
		}
		var def work.ChecklistDefinition
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&def); err != nil {
			return fmt.Errorf("decode workflow: %w", err)
		}
		if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
			return fmt.Errorf("workflow file must contain one JSON definition")
		}
		input := work.ChecklistPublish{Definition: def}
		if cmd.Flags().Changed("expected-version") {
			input.ExpectedVersion = &expected
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		result, err := l.PublishChecklist(cmd.Context(), ledger.PublishChecklistRequest{Publish: input})
		if err != nil {
			return err
		}
		published := result.Definition
		if format == cliout.JSON {
			return cliout.EmitNDJSON(cmd.OutOrStdout(), []work.ChecklistDefinition{published})
		}
		if format == cliout.Plain {
			fmt.Fprintln(cmd.OutOrStdout(), published.Name)
		} else {
			fmt.Fprintf(cmd.OutOrStdout(), "Published %s v%d · %d steps\n", published.Name, published.Version, len(published.Steps))
		}
		return nil
	}
	cmd.Flags().StringVar(&path, "file", "", cli.Flag(cli.Optional, "Workflow definition JSON", "path, or - for stdin", ""))
	cmd.Flags().IntVar(&expected, "expected-version", 0, cli.Flag(cli.Optional, "Require this current latest version", "0 for a new workflow", ""))
	cmd.Flags().BoolVar(&scaffold, "scaffold", false, cli.Flag(cli.Optional, "Print a starter definition without writing", "", ""))
	return cmd
}

func checklistStartCmd() *cli.Command {
	var input work.ChecklistStart
	cmd := &cli.Command{Use: "start", Short: "Start a checklist run from a named workflow", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		if _, err := cliout.Resolve(cmd); err != nil {
			return err
		}
		if strings.TrimSpace(input.Name) == "" {
			return fmt.Errorf("--name is required")
		}
		input.Actor = commandActor(cmd)
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		started, err := l.StartChecklistRun(cmd.Context(), ledger.StartChecklistRunRequest{Start: input})
		if err != nil {
			return err
		}
		return printChecklistRun(cmd, started.Run, false)
	}
	cmd.Flags().StringVarP(&input.Name, "name", "n", "", cli.Flag(cli.Required, "Workflow name", "", ""))
	cmd.Flags().IntVar(&input.Version, "version", 0, cli.Flag(cli.Optional, "Template version", "non-negative integer", "latest"))
	cmd.Flags().StringVarP(&input.Title, "title", "t", "", cli.Flag(cli.Optional, "Name this attempt", "", "template title"))
	cmd.Flags().StringVar(&input.Context, "context", "", cli.Flag(cli.Optional, "Target version, source revision, or other run context", "", ""))
	cmd.Flags().StringVarP(&input.Repo, "repo", "r", "", cli.Flag(cli.Optional, "Repository label", "", ""))
	cmd.Flags().StringVar(&input.IdempotencyKey, "idempotency-key", "", cli.Flag(cli.Optional, "Reuse when retrying this same start", "", ""))
	addAuthorFlag(cmd)
	return cmd
}

func checklistRunsCmd() *cli.Command {
	var filter work.ChecklistRunFilter
	cmd := &cli.Command{Use: "runs", Short: "Browse workflow runs with filters and pagination", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		listed, err := l.ListChecklistRuns(cmd.Context(), ledger.ListChecklistRunsRequest{Filter: filter})
		if err != nil {
			return err
		}
		page := listed.Page
		if format == cliout.JSON {
			if err := cliout.EmitNDJSON(cmd.OutOrStdout(), page.Runs); err != nil {
				return err
			}
		} else {
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			for _, r := range page.Runs {
				if format == cliout.Plain {
					fmt.Fprintln(w, r.Key)
				} else {
					fmt.Fprintf(w, "%s\t%s\t%d/%d required\t%s\t%s\n", r.Key, r.Status, r.RequiredDone, r.RequiredTotal, r.Name, r.Title)
				}
			}
			if err := w.Flush(); err != nil {
				return err
			}
			if len(page.Runs) == 0 && format == cliout.Pretty {
				fmt.Fprintln(cmd.OutOrStdout(), "No matching runs. Start one with workflow start --name <name>.")
			}
		}
		if page.Page < page.Pages {
			fmt.Fprintf(cmd.ErrOrStderr(), "Page %d/%d · %d runs. Continue with --page %d (keep the same filters).\n", page.Page, page.Pages, page.Total, page.Page+1)
		}
		return nil
	}
	cmd.Flags().StringVarP(&filter.Name, "name", "n", "", cli.Flag(cli.Optional, "Workflow name", "", ""))
	cmd.Flags().StringVarP(&filter.Status, "status", "s", "", cli.Flag(cli.Optional, "Run status", "in_progress|done|cancelled", "all"))
	cmd.Flags().StringVarP(&filter.Repo, "repo", "r", "", cli.Flag(cli.Optional, "Repository label", "", ""))
	cmd.Flags().StringVarP(&filter.Query, "query", "q", "", cli.Flag(cli.Optional, "Search run id, name, title, or repository", "", ""))
	cmd.Flags().IntVar(&filter.Page, "page", 1, cli.Flag(cli.Optional, "Result page", "positive integer", "1"))
	cmd.Flags().IntVar(&filter.Limit, "limit", 50, cli.Flag(cli.Optional, "Maximum results", "1..200", "50"))
	return cmd
}

func checklistRunCmd() *cli.Command {
	var key string
	var history bool
	cmd := &cli.Command{Use: "run", Short: "Read one run's checklist, context, and evidence", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		if _, err := cliout.Resolve(cmd); err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		shown, err := l.ShowChecklistRun(cmd.Context(), ledger.ShowChecklistRunRequest{Run: key})
		if err != nil {
			return err
		}
		return printChecklistRun(cmd, shown.Run, history)
	}
	cmd.Flags().StringVar(&key, "id", "", cli.Flag(cli.Required, "Run key", "WR-n", ""))
	cmd.Flags().BoolVar(&history, "history", false, cli.Flag(cli.Optional, "Include the audit history in pretty output", "", ""))
	return cmd
}

func checklistNextCmd() *cli.Command {
	var key string
	cmd := &cli.Command{Use: "next", Short: "Read the next unresolved step and whether the run can finish", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		answered, err := l.NextChecklistStep(cmd.Context(), ledger.NextChecklistStepRequest{Run: key})
		if err != nil {
			return err
		}
		next := answered.Next
		if format == cliout.JSON {
			return cliout.EmitNDJSON(cmd.OutOrStdout(), []work.ChecklistNext{next})
		}
		if format == cliout.Plain {
			if next.Step != nil {
				fmt.Fprintln(cmd.OutOrStdout(), next.Step.Key)
			}
			return nil
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%s · %s · %s\n", next.Run, next.Status, next.Title)
		if next.Context != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "\n%s\n", next.Context)
		}
		if next.Instructions != "" {
			fmt.Fprintf(cmd.OutOrStdout(), "\n%s\n", next.Instructions)
		}
		if next.Step != nil {
			step := next.Step
			fmt.Fprintf(cmd.OutOrStdout(), "\n%s · %s [%s]\n%s\n", step.Key, step.Title, step.Status, step.Instructions)
			if step.Note != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "\nNote: %s\n", step.Note)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "\nRecord: bitwing workflow step --run %s --step %s --status done --evidence-file <path>\n", next.Run, step.Key)
		}
		if next.ReadyToFinish {
			fmt.Fprintf(cmd.OutOrStdout(), "\nAll required steps are done. Finish: bitwing workflow finish --run %s\n", next.Run)
		}
		return nil
	}
	cmd.Flags().StringVar(&key, "run", "", cli.Flag(cli.Required, "Run key", "WR-n", ""))
	return cmd
}

func checklistStepCmd() *cli.Command {
	var key, step string
	var input work.ChecklistStepUpdate
	var expected int
	cmd := &cli.Command{Use: "step", Short: "Record a checklist step outcome with evidence or a blocker", Long: `Step states: pending, in_progress, blocked, done, skipped.
Done needs evidence. Blocked needs a note. Only optional steps can be skipped,
with a note explaining why. Step updates replace notes and evidence; include
both values when retaining them. Finished runs cannot be edited.`, Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		if _, err := cliout.Resolve(cmd); err != nil {
			return err
		}
		var err error
		input.Evidence, err = resolveBodyFlag(cmd, "evidence", input.Evidence, "evidence-file")
		if err != nil {
			return err
		}
		input.Note, err = resolveBodyFlag(cmd, "note", input.Note, "note-file")
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("expected-revision") {
			input.ExpectedRevision = &expected
		}
		input.Actor = commandActor(cmd)
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		updated, err := l.UpdateChecklistStep(cmd.Context(), ledger.UpdateChecklistStepRequest{Run: key, Step: step, Update: input})
		if err != nil {
			return err
		}
		return printChecklistRun(cmd, updated.Run, false)
	}
	cmd.Flags().StringVar(&key, "run", "", cli.Flag(cli.Required, "Run key", "WR-n", ""))
	cmd.Flags().StringVar(&step, "step", "", cli.Flag(cli.Required, "Step key", "", ""))
	cmd.Flags().StringVarP(&input.Status, "status", "s", "", cli.Flag(cli.Required, "Step state", "pending|in_progress|blocked|done|skipped", ""))
	cmd.Flags().StringVar(&input.Evidence, "evidence", "", cli.Flag(cli.Optional, "Completion evidence such as results, artifact identities, or links", "", ""))
	cmd.Flags().StringVar(&input.Note, "note", "", cli.Flag(cli.Optional, "Progress note, blocker, or skip reason", "", ""))
	addBodyFileFlag(cmd, "evidence-file", "Read completion evidence from a file")
	addBodyFileFlag(cmd, "note-file", "Read a note from a file")
	cmd.Flags().IntVar(&expected, "expected-revision", 0, cli.Flag(cli.Optional, "Require the loaded step revision", "non-negative integer", ""))
	cmd.Flags().StringVar(&input.IdempotencyKey, "idempotency-key", "", cli.Flag(cli.Optional, "Reuse when retrying this same edit", "", ""))
	addAuthorFlag(cmd)
	return cmd
}

func checklistFinishCmd() *cli.Command {
	var key, note string
	cmd := &cli.Command{Use: "finish", Short: "Finish a run after every required step has evidence", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		if _, err := cliout.Resolve(cmd); err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		finished, err := l.FinishChecklistRun(cmd.Context(), ledger.FinishChecklistRunRequest{Run: key, Finish: work.ChecklistFinish{Actor: commandActor(cmd), Note: note}})
		if err != nil {
			return err
		}
		return printChecklistRun(cmd, finished.Run, false)
	}
	cmd.Flags().StringVar(&key, "run", "", cli.Flag(cli.Required, "Run key", "WR-n", ""))
	cmd.Flags().StringVar(&note, "note", "", cli.Flag(cli.Optional, "Closing note", "", ""))
	addAuthorFlag(cmd)
	return cmd
}

func checklistCancelCmd() *cli.Command {
	var key, reason string
	cmd := &cli.Command{Use: "cancel", Short: "Cancel a run with a reason, preserving its checklist and history", Args: cli.NoArgs}
	cmd.RunE = func(cmd *cli.Command, _ []string) error {
		if _, err := cliout.Resolve(cmd); err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		cancelled, err := l.CancelChecklistRun(cmd.Context(), ledger.CancelChecklistRunRequest{Run: key, Cancel: work.ChecklistCancel{Actor: commandActor(cmd), Reason: reason}})
		if err != nil {
			return err
		}
		return printChecklistRun(cmd, cancelled.Run, false)
	}
	cmd.Flags().StringVar(&key, "run", "", cli.Flag(cli.Required, "Run key", "WR-n", ""))
	cmd.Flags().StringVar(&reason, "reason", "", cli.Flag(cli.Required, "Why this attempt is stopping", "", ""))
	addAuthorFlag(cmd)
	return cmd
}

func printChecklistRun(cmd *cli.Command, run work.ChecklistRun, history bool) error {
	format, err := cliout.Resolve(cmd)
	if err != nil {
		return err
	}
	if format == cliout.JSON {
		return cliout.EmitNDJSON(cmd.OutOrStdout(), []work.ChecklistRun{run})
	}
	if format == cliout.Plain {
		fmt.Fprintln(cmd.OutOrStdout(), run.Key)
		return nil
	}
	done, total := 0, 0
	for _, s := range run.Steps {
		if s.Required {
			total++
			if s.Status == work.ChecklistStepDone {
				done++
			}
		}
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s · %s\n%s · %s v%d · %d/%d required\n", run.Key, run.Title, run.Status, run.Name, run.Version, done, total)
	if run.Context != "" {
		fmt.Fprintf(out, "\n%s\n", run.Context)
	}
	if run.Definition.Instructions != "" {
		fmt.Fprintf(out, "\n%s\n", run.Definition.Instructions)
	}
	for _, step := range run.Steps {
		mark := "○"
		switch step.Status {
		case "done":
			mark = "✓"
		case "blocked":
			mark = "!"
		case "in_progress":
			mark = "→"
		case "skipped":
			mark = "−"
		}
		optional := ""
		if !step.Required {
			optional = " (optional)"
		}
		fmt.Fprintf(out, "\n%s %s · %s [%s]%s\n", mark, step.Key, step.Title, step.Status, optional)
		if step.Note != "" {
			fmt.Fprintf(out, "  Note: %s\n", step.Note)
		}
		if step.Evidence != "" {
			fmt.Fprintf(out, "  Evidence: %s\n", step.Evidence)
		}
	}
	if history {
		fmt.Fprintln(out, "\nHistory")
		for _, e := range run.Events {
			fmt.Fprintf(out, "%s · %s · %s %s → %s\n", e.CreatedAt.Format("2006-01-02 15:04"), e.Actor, e.Kind, e.Step, e.To)
			if e.Note != "" {
				fmt.Fprintln(out, "  "+e.Note)
			}
		}
	}
	if run.Status == work.ChecklistRunInProgress {
		fmt.Fprintf(out, "\nNext: bitwing workflow next --run %s\n", run.Key)
	}
	return nil
}

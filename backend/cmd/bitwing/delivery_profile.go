package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func deliveryProfileCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "delivery-profile",
		Short: "Publish and inspect immutable repository delivery contracts",
		Long: `Delivery profiles are repository-owned, versioned declarations of the
planning, build, review, documentation, release, and verification decisions a
ticket may owe. Bitwing stores their prompts and opaque policy references but
does not resolve a reference, run a check, or spawn an actor.`,
	}
	cmd.AddCommand(deliveryProfileListCmd(), deliveryProfileShowCmd(), deliveryProfilePublishCmd())
	return cmd
}

func deliveryProfileListCmd() *cli.Command {
	cmd := &cli.Command{Use: "list", Short: "List every published delivery-profile version", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		listed, err := l.ListDeliveryProfiles(cmd.Context(), ledger.ListDeliveryProfilesRequest{})
		if err != nil {
			return err
		}
		if format == cliout.JSON {
			for _, profile := range listed.Profiles {
				if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"key": profile.Key, "version": profile.Version, "repository": profile.Selector.Repository, "stages": len(profile.Stages)}); err != nil {
					return err
				}
			}
			return nil
		}
		for _, profile := range listed.Profiles {
			if format == cliout.Plain {
				fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\n", profile.Key, profile.Version)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\t%s\t%d stages\n", profile.Key, profile.Version, profile.Selector.Repository, len(profile.Stages))
			}
		}
		return nil
	}}
	return cmd
}

func deliveryProfileShowCmd() *cli.Command {
	var key string
	var version int
	cmd := &cli.Command{Use: "show", Short: "Show one delivery-profile version (latest by default)", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("--key is required")
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		shown, err := l.ShowDeliveryProfile(cmd.Context(), ledger.ShowDeliveryProfileRequest{Key: key, Version: version})
		if err != nil {
			return err
		}
		if format == cliout.Plain {
			fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\n", shown.Profile.Key, shown.Profile.Version)
			return nil
		}
		return cliout.Record(cmd, shown.Profile, fmt.Sprintf("%s@%d", shown.Profile.Key, shown.Profile.Version))
	}}
	cmd.Flags().StringVar(&key, "key", "", cli.Flag(cli.Required, "Delivery-profile key", "", ""))
	cmd.Flags().IntVar(&version, "version", 0, cli.Flag(cli.Optional, "Pinned version (latest when omitted)", "positive integer", "latest"))
	return cmd
}

func deliveryProfilePublishCmd() *cli.Command {
	var path string
	cmd := &cli.Command{Use: "publish", Short: "Append an immutable delivery-profile version from JSON", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		format, err := cliout.Resolve(cmd)
		if err != nil {
			return err
		}
		if strings.TrimSpace(path) == "" {
			return fmt.Errorf("--file is required")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var profile work.DeliveryProfileDefinition
		if err := json.Unmarshal(raw, &profile); err != nil {
			return fmt.Errorf("decode delivery profile: %w", err)
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		published, err := l.PutDeliveryProfile(cmd.Context(), ledger.PutDeliveryProfileRequest{Profile: profile})
		if err != nil {
			return err
		}
		if format == cliout.Plain {
			fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\n", published.Profile.Key, published.Profile.Version)
			return nil
		}
		return cliout.Record(cmd, published.Profile, fmt.Sprintf("%s@%d", published.Profile.Key, published.Profile.Version))
	}}
	cmd.Flags().StringVar(&path, "file", "", cli.Flag(cli.Required, "Delivery-profile definition JSON", "path", ""))
	return cmd
}

func ticketContractCmd() *cli.Command {
	cmd := &cli.Command{Use: "contract", Short: "Inspect repository delivery obligations and record exceptions"}
	cmd.AddCommand(ticketContractPinCmd(), ticketContractOptOutCmd(), ticketContractShowCmd())
	return cmd
}

func ticketContractPinCmd() *cli.Command {
	var ticketKey, repo string
	cmd := &cli.Command{Use: "pin", Short: "Repair or explicitly opt into a repository contract", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		pinned, err := l.PinDeliveryProfiles(cmd.Context(), ledger.PinDeliveryProfilesRequest{Ticket: ticketKey, Repo: repo})
		if err != nil {
			return err
		}
		for _, pin := range pinned.Pins {
			if err := cliout.Record(cmd, pin, pin.Repository); err != nil {
				return err
			}
		}
		return nil
	}}
	cmd.Flags().StringVarP(&ticketKey, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, "Pin only this repository (all ticket repositories when omitted)", "", "all"))
	return cmd
}

func ticketContractOptOutCmd() *cli.Command {
	var ticketKey, repo, reason string
	cmd := &cli.Command{Use: "opt-out", Short: "Record why a repository profile does not apply", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		if strings.TrimSpace(ticketKey) == "" {
			return fmt.Errorf("--id is required")
		}
		if strings.TrimSpace(repo) == "" {
			return fmt.Errorf("--repo is required")
		}
		if strings.TrimSpace(reason) == "" {
			return fmt.Errorf("--reason is required")
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		decided, err := l.OptOutDeliveryProfile(cmd.Context(), ledger.OptOutDeliveryProfileRequest{
			Ticket: ticketKey,
			Repo:   repo,
			Reason: reason,
			Actor:  commandActor(cmd),
		})
		if err != nil {
			return err
		}
		return cliout.Record(cmd, decided.OptOut, repo)
	}}
	cmd.Flags().StringVarP(&ticketKey, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Required, "Associated repository", "", ""))
	cmd.Flags().StringVar(&reason, "reason", "", cli.Flag(cli.Required, "Why the matching profile does not apply", "", ""))
	addAuthorFlag(cmd)
	return cmd
}

func ticketContractShowCmd() *cli.Command {
	var ticketKey string
	cmd := &cli.Command{Use: "show", Short: "Show pinned obligations, dispositions, and elapsed time", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		shown, err := l.TicketDeliveryContract(cmd.Context(), ledger.TicketDeliveryContractRequest{Ticket: ticketKey})
		if err != nil {
			return err
		}
		return cliout.Record(cmd, shown.Contract, ticketKey)
	}}
	cmd.Flags().StringVarP(&ticketKey, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	return cmd
}

func ticketStageCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "stage",
		Short: "Record timed attempts against a pinned delivery contract",
		Long: `Record timed attempts against a pinned delivery contract.

A stage attempt needs the ticket's matching delivery profile pinned. Moving the
ticket to in_flight pins it; 'stage start' also pins it on demand for a ticket
that has none, so a scripted close does not have to order the two.

Close a whole ticket in one call with 'bitwing ticket status -s done --report-file'.`,
	}
	cmd.AddCommand(ticketStageStartCmd(), ticketStageCompleteCmd(), ticketStageListCmd())
	return cmd
}

func ticketStageStartCmd() *cli.Command {
	var ticketKey, repo, stage, holder, revision, releaseID string
	cmd := &cli.Command{Use: "start", Short: "Start a repeatable delivery-stage attempt", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		if err := cli.CheckRequired(cmd, "id", "stage", "holder"); err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		started, err := l.StartDeliveryStage(cmd.Context(), ledger.StartDeliveryStageRequest{
			Ticket:    ticketKey,
			Repo:      repo,
			Stage:     stage,
			Holder:    holder,
			Revision:  revision,
			ReleaseID: releaseID,
		})
		if err != nil {
			return err
		}
		return cliout.Record(cmd, started.Run, started.Run.ID)
	}}
	cmd.Flags().StringVarP(&ticketKey, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVarP(&repo, "repo", "r", "", cli.Flag(cli.Optional, "Pinned repository (ticket repository when omitted)", "", "ticket repo"))
	cmd.Flags().StringVar(&stage, "stage", "", cli.Flag(cli.Required, "Stage key from the pinned profile", "", ""))
	cmd.Flags().StringVar(&holder, "holder", "", cli.Flag(cli.Required, "Opaque execution holder", "opaque string", ""))
	cmd.Flags().StringVar(&revision, "revision", "", cli.Flag(cli.Optional, "Opaque candidate revision", "", ""))
	cmd.Flags().StringVar(&releaseID, "release", "", cli.Flag(cli.Optional, "Opaque release identity", "", ""))
	return cmd
}

func ticketStageCompleteCmd() *cli.Command {
	var ticketKey, holder, outcome, reason, revision, releaseID string
	var runID int64
	var evidence []int64
	cmd := &cli.Command{Use: "complete", Short: "Complete a stage attempt with evidence or an explicit disposition", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		if err := cli.CheckRequired(cmd, "id", "run", "holder", "outcome"); err != nil {
			return err
		}
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		completed, err := l.CompleteDeliveryStage(cmd.Context(), ledger.CompleteDeliveryStageRequest{
			Ticket:      ticketKey,
			RunID:       runID,
			Holder:      holder,
			Outcome:     outcome,
			Reason:      reason,
			EvidenceIDs: evidence,
			Revision:    revision,
			ReleaseID:   releaseID,
		})
		if err != nil {
			return err
		}
		return cliout.Record(cmd, completed.Run, completed.Run.ID)
	}}
	cmd.Flags().StringVarP(&ticketKey, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().Int64Var(&runID, "run", 0, cli.Flag(cli.Required, "Stage-run ID", "positive integer", ""))
	cmd.Flags().StringVar(&holder, "holder", "", cli.Flag(cli.Required, "Opaque holder that started the run", "opaque string", ""))
	cmd.Flags().StringVar(&outcome, "outcome", "", cli.Flag(cli.Required, "Disposition: success | failed | waived | not_applicable", "", ""))
	cmd.Flags().StringVarP(&reason, "reason", "m", "", cli.Flag(cli.Optional, "Required reason for failed, waived, or not_applicable", "", ""))
	cmd.Flags().Int64SliceVar(&evidence, "evidence", nil, cli.Flag(cli.Optional, "Existing workflow-evidence IDs (repeatable)", "integer", ""))
	cmd.Flags().StringVar(&revision, "revision", "", cli.Flag(cli.Optional, "Opaque final revision", "", "start value"))
	cmd.Flags().StringVar(&releaseID, "release", "", cli.Flag(cli.Optional, "Opaque release identity", "", "start value"))
	return cmd
}

func ticketStageListCmd() *cli.Command {
	var ticketKey string
	cmd := &cli.Command{Use: "list", Short: "List every delivery-stage attempt oldest first", Args: cli.NoArgs, RunE: func(cmd *cli.Command, _ []string) error {
		l, err := openLedger(cmd.Context())
		if err != nil {
			return err
		}
		defer func() { _ = l.Close() }()
		listed, err := l.ListDeliveryStageRuns(cmd.Context(), ledger.ListDeliveryStageRunsRequest{Ticket: ticketKey})
		if err != nil {
			return err
		}
		for _, run := range listed.Runs {
			if err := cliout.Record(cmd, run, run.ID); err != nil {
				return err
			}
		}
		return nil
	}}
	cmd.Flags().StringVarP(&ticketKey, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	return cmd
}

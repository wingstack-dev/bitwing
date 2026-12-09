package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func ticketWorkflowCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "workflow",
		Short: "Discover and publish immutable ticket workflows",
		Long:  "Workflow definitions contain ledger state, legal transitions, queue presentation, and generic evidence requirements. They never contain agent or provider policy.",
	}
	cmd.AddCommand(workflowListCmd(), workflowShowCmd(), workflowPublishCmd())
	return cmd
}

func workflowListCmd() *cli.Command {
	cmd := &cli.Command{
		Use: "list", Short: "List every published workflow version", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			listed, err := l.ListTicketWorkflows(cmd.Context(), ledger.ListTicketWorkflowsRequest{})
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				for _, def := range listed.Definitions {
					if err := cliout.EmitJSON(cmd.OutOrStdout(), map[string]any{"key": def.Key, "version": def.Version, "title": def.Title}); err != nil {
						return err
					}
				}
				return nil
			}
			for _, def := range listed.Definitions {
				if format == cliout.Plain {
					fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\n", def.Key, def.Version)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\t%s\n", def.Key, def.Version, def.Title)
				}
			}
			return nil
		},
	}
	return cmd
}

func workflowShowCmd() *cli.Command {
	var key string
	var version int
	cmd := &cli.Command{
		Use: "show", Short: "Show one workflow version (latest by default)", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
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
			shown, err := l.ShowTicketWorkflow(cmd.Context(), ledger.ShowTicketWorkflowRequest{Key: key, Version: version})
			if err != nil {
				return err
			}
			if format == cliout.Plain {
				fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\n", shown.Definition.Key, shown.Definition.Version)
				return nil
			}
			return cliout.Record(cmd, shown.Definition, fmt.Sprintf("%s@%d", shown.Definition.Key, shown.Definition.Version))
		},
	}
	cmd.Flags().StringVar(&key, "key", "", cli.Flag(cli.Required, "Workflow key", "", ""))
	cmd.Flags().IntVar(&version, "version", 0, cli.Flag(cli.Optional, "Pinned version (latest when omitted)", "positive integer", "latest"))
	return cmd
}

func workflowPublishCmd() *cli.Command {
	var path string
	cmd := &cli.Command{
		Use: "publish", Short: "Append an immutable workflow version from JSON", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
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
			var def work.WorkflowDefinition
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&def); err != nil {
				return fmt.Errorf("decode workflow: %w", err)
			}
			if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
				if err == nil {
					err = errors.New("multiple JSON values")
				}
				return fmt.Errorf("decode workflow: %w", err)
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			result, err := l.PutTicketWorkflow(cmd.Context(), ledger.PutTicketWorkflowRequest{Definition: def})
			if err != nil {
				return err
			}
			if format == cliout.Plain {
				fmt.Fprintf(cmd.OutOrStdout(), "%s@%d\n", result.Definition.Key, result.Definition.Version)
				return nil
			}
			return cliout.Record(cmd, result.Definition, fmt.Sprintf("%s@%d", result.Definition.Key, result.Definition.Version))
		},
	}
	cmd.Flags().StringVar(&path, "file", "", cli.Flag(cli.Required, "Workflow definition JSON", "path", ""))
	return cmd
}

func ticketTransitionsCmd() *cli.Command {
	var ticketID, revision string
	cmd := &cli.Command{
		Use: "transitions", Short: "Discover legal transitions from a ticket's pinned workflow", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			discovered, err := l.TicketTransitions(cmd.Context(), ledger.TicketTransitionsRequest{Ticket: ticketID, Revision: revision})
			if err != nil {
				return err
			}
			for _, transition := range discovered.Transitions {
				if err := cliout.Record(cmd, transition, transition.Name); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&revision, "revision", "", cli.Flag(cli.Optional, "Candidate revision used to evaluate evidence", "", ""))
	return cmd
}

func ticketTransitionCmd() *cli.Command {
	var ticketID, name, revision, idempotencyKey string
	cmd := &cli.Command{
		Use: "transition", Short: "Apply a named transition from a ticket's pinned workflow", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if strings.TrimSpace(name) == "" {
				return fmt.Errorf("--name is required")
			}
			if strings.TrimSpace(idempotencyKey) == "" {
				return fmt.Errorf("--idempotency-key is required")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			applied, err := l.TransitionTicket(cmd.Context(), ledger.TransitionTicketRequest{
				Ticket: ticketID, Name: name, Revision: revision, Actor: commandActor(cmd), IdempotencyKey: idempotencyKey,
			})
			if err != nil {
				return err
			}
			return cliout.Record(cmd, applied.Result, ticketID)
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&name, "name", "", cli.Flag(cli.Required, "Transition name", "", ""))
	cmd.Flags().StringVar(&revision, "revision", "", cli.Flag(cli.Optional, "Candidate revision for evidence gates", "", ""))
	cmd.Flags().StringVar(&idempotencyKey, "idempotency-key", "", cli.Flag(cli.Required, "Stable identity reused only when retrying this logical transition", "opaque string", ""))
	addAuthorFlag(cmd)
	return cmd
}

func ticketTransitionOccurrencesCmd() *cli.Command {
	var ticketID string
	var afterID int64
	cmd := &cli.Command{
		Use: "transition-occurrences", Short: "List durable custom-workflow transition receipts", Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if afterID < 0 {
				return fmt.Errorf("--after cannot be negative")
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
			listed, err := l.TicketTransitionOccurrences(cmd.Context(), ledger.TicketTransitionOccurrencesRequest{Ticket: ticketID, After: afterID})
			if err != nil {
				return err
			}
			if format == cliout.JSON {
				return cliout.EmitNDJSON(cmd.OutOrStdout(), listed.Occurrences)
			}
			for _, occurrence := range listed.Occurrences {
				if format == cliout.Plain {
					fmt.Fprintln(cmd.OutOrStdout(), occurrence.ID)
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%d\t%s@%d\t%s\t%s -> %s\t%s\n",
					occurrence.ID, occurrence.WorkflowKey, occurrence.WorkflowVersion,
					occurrence.TransitionName, occurrence.FromState, occurrence.ToState, occurrence.IdempotencyKey)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().Int64Var(&afterID, "after", 0, cli.Flag(cli.Optional, "Return occurrence IDs after this cursor", "non-negative integer", "0"))
	return cmd
}

func ticketEvidenceCmd() *cli.Command {
	var ticketID, kind, revision, payload string
	cmd := &cli.Command{
		Use: "evidence", Short: "Record opaque workflow evidence for a ticket",
		Long: `Record opaque workflow evidence for a ticket. Bitwing stores the payload
and never reads it.

Recording evidence pins the ticket's matching delivery profiles when it has
none, the same snapshot the move to in_flight takes, so evidence and the stages
that cite it always describe one pinned contract.`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			if strings.TrimSpace(kind) == "" {
				return fmt.Errorf("--kind is required")
			}
			if payload == "" {
				payload = "{}"
			}
			if !json.Valid([]byte(payload)) {
				return fmt.Errorf("--payload must be valid JSON")
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			recorded, err := l.RecordWorkflowEvidence(cmd.Context(), ledger.RecordWorkflowEvidenceRequest{
				Ticket:   ticketID,
				Evidence: work.WorkflowEvidence{Kind: kind, Revision: revision, Payload: json.RawMessage(payload), Actor: commandActor(cmd)},
			})
			if err != nil {
				return err
			}
			return cliout.Record(cmd, recorded.Evidence, recorded.Evidence.ID)
		},
	}
	cmd.Flags().StringVarP(&ticketID, "id", "i", "", cli.Flag(cli.Required, "Ticket key", "", ""))
	cmd.Flags().StringVar(&kind, "kind", "", cli.Flag(cli.Required, "Evidence kind required by the workflow", "", ""))
	cmd.Flags().StringVar(&revision, "revision", "", cli.Flag(cli.Optional, "Revision this evidence describes", "", ""))
	cmd.Flags().StringVar(&payload, "payload", "", cli.Flag(cli.Optional, "Opaque JSON payload", "JSON", "{}"))
	addAuthorFlag(cmd)
	return cmd
}

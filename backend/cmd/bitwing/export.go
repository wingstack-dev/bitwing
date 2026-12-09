package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
	"github.com/wingstack-dev/bitwing/backend/internal/work"

	"gopkg.in/yaml.v3"
)

type exportTicket struct {
	ID                    string          `yaml:"id"`
	Title                 string          `yaml:"title"`
	Status                string          `yaml:"status"`
	Priority              string          `yaml:"priority"`
	Repo                  string          `yaml:"repo,omitempty"`
	Labels                []string        `yaml:"labels,omitempty"`
	Body                  string          `yaml:"body,omitempty"`
	CreatedAt             time.Time       `yaml:"created_at"`
	UpdatedAt             time.Time       `yaml:"updated_at"`
	Comments              []exportComment `yaml:"comments,omitempty"`
	SnoozedUntil          *time.Time      `yaml:"snoozed_until,omitempty"`
	EffectiveSnoozedUntil *time.Time      `yaml:"effective_snoozed_until,omitempty"`
}

type exportComment struct {
	Author    string    `yaml:"author"`
	Body      string    `yaml:"body"`
	CreatedAt time.Time `yaml:"created_at"`
}

func ticketExportCmd() *cli.Command {
	var req ledger.ExportTicketsRequest
	var format string
	cmd := &cli.Command{
		Use:   "export",
		Short: "Export tickets (with comments) as markdown or YAML",
		Long: `Write a flat-file snapshot of the ticket database to stdout, for
committing alongside code or handing to an agent as a single file.

Examples:
  bitwing ticket export -o plain > TICKETS.md
  bitwing ticket export --format yaml --all -o plain > tickets.yaml
  bitwing ticket export --label governance`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			if format != "md" && format != "yaml" {
				return fmt.Errorf("invalid --format %q: must be md or yaml", format)
			}
			l, err := openLedger(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = l.Close() }()
			exported, err := l.ExportTickets(cmd.Context(), req)
			if err != nil {
				return err
			}
			snapshot := make([]exportTicket, 0, len(exported.Tickets))
			for _, e := range exported.Tickets {
				t := e.Ticket
				et := exportTicket{
					ID: t.Key, Title: t.Title, Status: t.Status, Priority: t.Priority,
					Repo: t.Repo, Labels: t.Labels, Body: t.Body,
					CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
					SnoozedUntil: t.SnoozedUntil, EffectiveSnoozedUntil: t.EffectiveSnoozedUntil,
				}
				for _, c := range e.Comments {
					et.Comments = append(et.Comments, exportComment{Author: c.Author, Body: c.Body, CreatedAt: c.CreatedAt})
				}
				snapshot = append(snapshot, et)
			}
			mode, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if format == "yaml" {
				data, err := yaml.Marshal(snapshot)
				if err != nil {
					return err
				}
				return cliout.WriteText(cmd.OutOrStdout(), mode, "document", string(data))
			}
			var content bytes.Buffer
			if err := writeMarkdownExport(&content, snapshot); err != nil {
				return err
			}
			return cliout.WriteText(cmd.OutOrStdout(), mode, "document", content.String())
		},
	}
	cmd.Flags().StringVar(&format, "format", "md", cli.Flag(cli.Optional, "Export format", "md, yaml", "md"))
	cmd.Flags().StringVarP(&req.Status, "status", "s", "", cli.Flag(cli.Optional, "Filter by status", strings.Join(work.TicketStatuses, ", "), ""))
	cmd.Flags().StringVarP(&req.Priority, "priority", "p", "", cli.Flag(cli.Optional, "Filter by priority", "P0, P1, P2, P3", ""))
	cmd.Flags().StringVarP(&req.Repo, "repo", "r", "", cli.Flag(cli.Optional, "Filter by repo", "", ""))
	cmd.Flags().StringVarP(&req.Label, "label", "l", "", cli.Flag(cli.Optional, "Filter by label", "", ""))
	cmd.Flags().BoolVar(&req.All, "all", false, cli.Flag(cli.Optional, "Include done and cancelled tickets", "", ""))
	return cmd
}

func writeMarkdownExport(out io.Writer, tickets []exportTicket) error {
	fmt.Fprintf(out, "# Bitwing tickets\n\nExported %s. %d ticket(s).\n",
		time.Now().UTC().Format(time.RFC3339), len(tickets))
	for _, t := range tickets {
		fmt.Fprintf(out, "\n## %s %s\n\n", t.ID, t.Title)
		fmt.Fprintf(out, "- status: %s\n- priority: %s\n", t.Status, t.Priority)
		if t.EffectiveSnoozedUntil != nil {
			fmt.Fprintf(out, "- snoozed until: %s\n", t.EffectiveSnoozedUntil.Format(time.RFC3339))
		}
		if t.Repo != "" {
			fmt.Fprintf(out, "- repo: %s\n", t.Repo)
		}
		if len(t.Labels) > 0 {
			fmt.Fprintf(out, "- labels: %s\n", strings.Join(t.Labels, ", "))
		}
		if t.Body != "" {
			fmt.Fprintf(out, "\n%s\n", t.Body)
		}
		for _, c := range t.Comments {
			fmt.Fprintf(out, "\n> **%s** (%s): %s\n",
				c.Author, c.CreatedAt.Format("2006-01-02"), c.Body)
		}
	}
	return nil
}

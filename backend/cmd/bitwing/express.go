package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/env"
	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

func expressCmd() *cli.Command {
	var subject, message, kind, ticket, group string
	var files []string
	var all, push bool
	var maxFiles, maxLines int
	cmd := &cli.Command{
		Use:   "express",
		Short: "Commit and log a small, contained change",
		Long: `The express lane is the sanctioned fast path for small, contained, low-risk
changes -- a favicon swap, a config flip, a one-line fix. It commits the named
files and records the change as an activity-log entry without opening a ticket.

A size ceiling keeps the lane honest: a change touching more than --max-files
files or more than --max-lines changed lines is refused and should be tracked as
a ticket. The default ceiling is 5 files and 50 changed lines.

No ticket is created; the activity entry (A-n) is the record. A
change tied to an existing ticket can name it with -i, which links the entry and
the commit to that ticket without starting a cycle.

The commit itself goes through the same path as bitwing tools git commit: one at
a time per worktree, and a non-zero exit when it committed nothing.

Examples:
  bitwing tools git express -s "chore: swap favicon" -f web/favicon.ico
  bitwing tools git express -s "fix: correct a typo in help text" -f cmd/bitwing/info.go -k fix
  bitwing tools git express -s "style: bump agent-alder budget" -f config.yaml -m "raised agent-alder token budget" --push`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if subject == "" {
				return fmt.Errorf("--subject / -s is required\n  example: bitwing tools git express -s \"chore: swap favicon\" -f web/favicon.ico")
			}
			if len(files) == 0 && !all {
				return fmt.Errorf("name the change to land: pass -f <file> (repeatable) or -a to stage all changes")
			}
			bounds := work.ExpressBounds{MaxFiles: maxFiles, MaxLines: maxLines}
			var tickets []string
			if ticket != "" {
				tickets = []string{ticket}
			}
			o := &quickCommitOptions{
				subject:       subject,
				files:         files,
				all:           all,
				push:          push,
				tickets:       tickets,
				allowNoTicket: true,
				preCommit: func(gitRoot string) error {
					stat, err := env.StagedDiffStat(gitRoot)
					if err != nil {
						return err
					}
					return bounds.Check(stat.ChangedFiles, stat.ChangedLines)
				},
			}
			if err := o.run(cmd, nil); err != nil {
				return err
			}

			logMessage := message
			if logMessage == "" {
				logMessage = subject
			}
			s, err := openLocalStore(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { _ = s.Close() }()
			rec, err := s.RecordActivity(cmd.Context(), work.Activity{
				Message: logMessage,
				Kind:    kind,
				Actor:   commandActor(cmd),
				Ticket:  ticket,
				Group:   group,
				Commit:  o.committedSHA,
			})
			if err != nil {
				return err
			}
			return emitActivity(cmd, format, rec, "express")
		},
	}
	addAuthorFlag(cmd)
	cmd.Flags().StringVarP(&subject, "subject", "s", "",
		cli.Flag(cli.Required, "Commit subject (type: description)", "", ""))
	cmd.Flags().StringArrayVarP(&files, "file", "f", nil,
		cli.Flag(cli.Conditional, "File to stage (repeatable)", "", ""))
	cmd.Flags().BoolVarP(&all, "all", "a", false,
		cli.Flag(cli.Optional, "Stage all changes", "", ""))
	cmd.Flags().StringVarP(&message, "message", "m", "",
		cli.Flag(cli.Optional, "What happened, for the log (defaults to the subject)", "", ""))
	cmd.Flags().StringVarP(&kind, "kind", "k", "",
		cli.Flag(cli.Optional, "Activity kind", strings.Join(work.ActivityKinds, ", "), work.ActivityOther))
	cmd.Flags().StringVarP(&ticket, "ticket", "i", "",
		cli.Flag(cli.Optional, "Ticket this change concerned (links the log and commit; starts no cycle)", "", ""))
	cmd.Flags().StringVar(&group, "group", "",
		cli.Flag(cli.Optional, "Group this change concerned", "", ""))
	cmd.Flags().BoolVar(&push, "push", false,
		cli.Flag(cli.Optional, "Push after committing", "", ""))
	cmd.Flags().IntVar(&maxFiles, "max-files", work.DefaultExpressMaxFiles,
		cli.Flag(cli.Optional, "Express-lane cap on changed files", "", strconv.Itoa(work.DefaultExpressMaxFiles)))
	cmd.Flags().IntVar(&maxLines, "max-lines", work.DefaultExpressMaxLines,
		cli.Flag(cli.Optional, "Express-lane cap on changed lines", "", strconv.Itoa(work.DefaultExpressMaxLines)))
	return cmd
}

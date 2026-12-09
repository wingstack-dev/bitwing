package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

// Consumers should read vcs_revision and dirty rather than string-match installed.
type versionReport struct {
	Installed   string `json:"installed"`
	VCSRevision string `json:"vcs_revision,omitempty"`
	VCSTime     string `json:"vcs_time,omitempty"`
	Dirty       bool   `json:"dirty"`
	GoVersion   string `json:"go_version"`
	Binary      string `json:"binary"`
}

func buildVersionReport() versionReport {
	r := versionReport{Installed: "unknown"}
	if bin, err := os.Executable(); err == nil {
		r.Binary = bin
	}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return r
	}
	r.Installed = bi.Main.Version
	r.GoVersion = bi.GoVersion
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			r.VCSRevision = s.Value
		case "vcs.time":
			r.VCSTime = s.Value
		case "vcs.modified":
			r.Dirty = s.Value == "true"
		}
	}
	return r
}

func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

func versionCmd() *cli.Command {
	var dir string
	cmd := &cli.Command{
		Use:   "version",
		Short: "Show the installed bitwing build (commit, time, dirty state)",
		Long: `Reports where this binary came from. Bitwing installs from your local
source checkout, so the build is identified by git commit rather than a
release tag. Includes the configured local source comparison and caller project.
No remote version, service, migration or update is queried or performed. Use
"bitwing update --check" for the status contract and its exit codes.`,
		Args: sourceSelectionArgs,
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			r := buildVersionReport()
			check := localVersionCheck(cmd.Context(), selectedVersionSource(dir), r)
			card := versionCard{versionReport: r, Source: check.Available, Comparison: check.Status, Reason: check.Reason, Project: callerVersionProject(cmd.Context())}
			switch format {
			case cliout.JSON:
				return json.NewEncoder(cmd.OutOrStdout()).Encode(card)
			case cliout.Plain:
				fmt.Fprintln(cmd.OutOrStdout(), primaryBuildIdentity(check.Installed))
				return nil
			default:
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "Bitwing CLI\n  Build      %s\n  Binary     %s\n  Go         %s\n  Source     %s\n  Revision   %s\n  Comparison %s\n  Reason     %s\n", identityLabel(check.Installed), r.Binary, r.GoVersion, check.Available.Path, identityLabel(check.Available), check.Status, check.Reason)
				if card.Project != nil {
					fmt.Fprintf(out, "  Project    %s\n", card.Project.Path)
					if card.Project.Root != "" {
						fmt.Fprintf(out, "  Git root   %s (%s)\n", card.Project.Root, card.Project.Branch)
					}
				}
				fmt.Fprintln(out, "  Scope      local source only; remote freshness not checked")
				return nil
			}
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", cli.Flag(cli.Optional, "Local source checkout for comparison", "", "BITWING_SRC, source_dir, or the enclosing checkout"))
	return cmd
}

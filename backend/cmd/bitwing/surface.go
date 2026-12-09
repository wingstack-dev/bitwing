package main

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
)

// surfaceHeader is stripped before the snapshot file is compared, so it is not
// part of the contract.
const surfaceHeader = `# command paths, from the live command surface (hidden and aliases included)
# A bare line is a visible command; "path: hidden" is registered but off
# help and completion; "path: alias of X" is an alternate spelling of X.
`

func commandRows(root *cli.Command) []string {
	type entry struct{ path, qualifier string }
	var entries []entry
	var walk func(*cli.Command, string, bool)
	walk = func(parent *cli.Command, prefix string, hidden bool) {
		for _, cmd := range parent.Commands() {
			path := prefix + cmd.Name()
			hide := hidden || cmd.Hidden
			qualifier := ""
			if hide {
				qualifier = "hidden"
			}
			entries = append(entries, entry{path, qualifier})
			for _, alias := range cmd.Aliases {
				entries = append(entries, entry{prefix + alias, strings.TrimSpace(qualifier + " alias of " + path)})
			}
			walk(cmd, path+" ", hide)
		}
	}
	walk(root, "", false)
	// safety: sort paths before qualifiers, which would put a hidden group after its children.
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	rows := make([]string, 0, len(entries))
	for _, e := range entries {
		line := e.path
		if e.qualifier != "" {
			line += ": " + e.qualifier
		}
		rows = append(rows, line)
	}
	return rows
}

// surfaceSnapshot renders the committed .apisnapshot/cli.txt body.
func surfaceSnapshot() (string, error) {
	rows := commandRows(newRootCmd())
	if len(rows) == 0 {
		return "", fmt.Errorf("the command surface is empty")
	}
	return surfaceHeader + "\n" + strings.Join(rows, "\n") + "\n", nil
}

// surfaceDumpCommand is the generator behind bin/gen-surface.sh. It is hidden
// because a gate's exec target is not something to offer a human at a prompt.
func surfaceDumpCommand() *cli.Command {
	cmd := &cli.Command{
		Use:    "surface",
		Hidden: true,
		Short:  "Print every command path the binary dispatches",
		Long: `Print every command path bitwing dispatches, in the form the committed
surface snapshot uses, so a renamed or dropped command shows up as a diff.

  bitwing tools surface -o plain    # the snapshot body, for bin/gen-surface.sh`,
		Args: cli.NoArgs,
		RunE: func(cmd *cli.Command, _ []string) error {
			out := cmd.OutOrStdout()
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			rows := commandRows(newRootCmd())
			switch format {
			case cliout.JSON:
				// safety: unwrapped, because an envelope is what makes a truncated read
				// unparseable and its count is derivable from the lines.
				for _, row := range rows {
					if err := cliout.EmitJSON(out, map[string]string{"path": row}); err != nil {
						return err
					}
				}
				return nil
			case cliout.Plain:
				body, err := surfaceSnapshot()
				if err != nil {
					return err
				}
				_, err = io.WriteString(out, body)
				return err
			default:
				for _, r := range rows {
					fmt.Fprintln(out, r)
				}
				fmt.Fprintf(out, "%s %d command paths\n", cli.Green("✓"), len(rows))
				return nil
			}
		},
	}
	return cmd
}

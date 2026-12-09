// Package cliout provides TTY-aware output formatting: pretty for a terminal, JSON
// for pipes and agents, and an explicit -o/--output flag always wins.
package cliout

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"

	"golang.org/x/term"
)

type Format string

const (
	Pretty Format = "pretty"
	JSON   Format = "json"
	Plain  Format = "plain"
)

func Resolve(cmd *cli.Command) (Format, error) {
	v, _ := cmd.Flags().GetString("output")
	return ResolveFormat(v)
}

// ResolveFormat is Resolve for callers that do their own flag parsing.
func ResolveFormat(explicit string) (Format, error) {
	switch strings.ToLower(explicit) {
	case "":
		if IsInteractiveStdout() {
			return Pretty, nil
		}
		return JSON, nil
	case string(Pretty):
		return Pretty, nil
	case string(JSON):
		return JSON, nil
	case string(Plain):
		return Plain, nil
	default:
		return "", fmt.Errorf("invalid --output %q: must be pretty, json, or plain", explicit)
	}
}

// IsInteractiveStdout also checks environment hints, because Git Bash / MSYS2
// present pipes for their terminals.
func IsInteractiveStdout() bool {
	if term.IsTerminal(int(os.Stdout.Fd())) {
		return true
	}
	if runtime.GOOS != "windows" {
		return false
	}
	if os.Getenv("MSYSTEM") != "" {
		return true
	}
	if os.Getenv("TERM_PROGRAM") == "mintty" {
		return true
	}
	switch t := os.Getenv("TERM"); {
	case t == "":
		return false
	case strings.Contains(t, "xterm"), strings.Contains(t, "cygwin"):
		return true
	}
	return false
}

// EmitJSON writes one compact object per line; a list uses EmitNDJSON.
func EmitJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	return enc.Encode(v)
}

// EmitNDJSON writes one independently parseable object per line, no enclosing array:
// a truncating reader's only defense is `head`, so a cut-off read stays valid. A
// leading summary fact is its own first line; callers encode it before calling this.
func EmitNDJSON[T any](w io.Writer, records []T) error {
	enc := json.NewEncoder(w)
	for _, r := range records {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return nil
}

// WriteText emits prose or an artifact as a typed record in JSON mode.
func WriteText(w io.Writer, format Format, kind, text string) error {
	if format == JSON {
		return EmitJSON(w, struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}{kind, text})
	}
	_, err := io.WriteString(w, text)
	return err
}

// RequirePlain rejects an explicit structured --output before raw subprocess
// output starts. An unset --output counts as plain, so a service manager can
// run the command with stdout on a journal or pipe.
func RequirePlain(cmd *cli.Command) error {
	explicit, _ := cmd.Flags().GetString("output")
	if explicit == "" {
		return nil
	}
	format, err := ResolveFormat(explicit)
	if err != nil {
		return err
	}
	if format != Plain {
		return fmt.Errorf("%s emits raw subprocess output; use --output plain", cmd.CommandPath())
	}
	return nil
}

// Configure installs the output contract for help throughout a tree.
func Configure(cmd *cli.Command) {
	cmd.HelpE = func(c *cli.Command) error {
		format, err := Resolve(c)
		if err != nil {
			return err
		}
		return WriteText(c.OutOrStdout(), format, "help", c.HelpText())
	}
	for _, child := range cmd.Commands() {
		Configure(child)
	}
}

// Record renders a structured result, using its primary value for shell callers.
func Record(cmd *cli.Command, value, primary any) error {
	format, err := Resolve(cmd)
	if err != nil {
		return err
	}
	if format == Plain {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), primary)
		return err
	}
	if format == JSON {
		return EmitJSON(cmd.OutOrStdout(), value)
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

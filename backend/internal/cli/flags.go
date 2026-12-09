// Package cli provides shared CLI primitives for all bitwing commands.
package cli

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

func colored(code string, v any, subs ...any) string {
	text := fmt.Sprintf(fmt.Sprint(v), subs...)
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" || !term.IsTerminal(int(os.Stdout.Fd())) {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}
func Red(v any, subs ...any) string    { return colored("31", v, subs...) }
func Green(v any, subs ...any) string  { return colored("32", v, subs...) }
func Yellow(v any, subs ...any) string { return colored("33", v, subs...) }
func Cyan(v any, subs ...any) string   { return colored("36", v, subs...) }
func Dim(v any, subs ...any) string    { return colored("2", v, subs...) }

type FlagPriority int

const (
	Required FlagPriority = iota
	Conditional
	Optional
)

// Flag returns a formatted flag description for flag definitions:
//
//	cmd.Flags().StringP("repo", "r", "", cli.Flag(cli.Required, "GitHub repo name", "backend, frontend", ""))
func Flag(p FlagPriority, description, options, defaultVal string) string {
	var priority string
	switch p {
	case Required:
		priority = "[Req]"
	case Conditional:
		priority = "[Cond]"
	case Optional:
		priority = "[Opt]"
	}

	opts := ""
	if options != "" {
		opts = "(" + options + ")"
	}

	if defaultVal == "" {
		return fmt.Sprintf("%s %s %s", priority, description, opts)
	}
	return fmt.Sprintf("%s %s %s --- default: (%s)", priority, description, opts, defaultVal)
}

func isFlagSet(cmd *Command, name string) (bool, error) {
	f := cmd.Flags().Lookup(name)
	if f == nil {
		return false, fmt.Errorf("flag %s has not been registered on this command", Red("--"+name))
	}
	switch f.Value.Type() {
	case "bool":
		return cmd.Flags().GetBool(name)
	case "string":
		v, _ := cmd.Flags().GetString(name)
		return v != "", nil
	case "int":
		return f.Changed, nil
	default:
		return f.Changed, nil
	}
}

func CheckRequired(cmd *Command, flags ...string) error {
	var missing []string
	for _, name := range flags {
		set, err := isFlagSet(cmd, name)
		if err != nil {
			return err
		}
		if !set {
			missing = append(missing, "--"+name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("required flags not set: [%s]", Green(strings.Join(missing, ", ")))
	}
	return nil
}

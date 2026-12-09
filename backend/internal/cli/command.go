package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/pflag"
)

// Command holds Bitwing's route, help, and flag declarations. Dispatch and
// discovery use the same declarations so a registered route cannot lose its help.
type Command struct {
	Use, Short, Long, Example string
	Aliases                   []string
	Hidden                    bool
	Args                      func(*Command, []string) error
	RunE                      func(*Command, []string) error
	HelpE                     func(*Command) error
	PersistentPreRunE         func(*Command, []string) error
	parent                    *Command
	children                  []*Command
	flags, persistent         *pflag.FlagSet
	required                  []string
	exclusive, oneRequired    [][]string
	flagError                 func(*Command, error) error
	args                      []string
	out, errOut               io.Writer
	in                        io.Reader
}

func (c *Command) Name() string {
	fields := strings.Fields(c.Use)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
func (c *Command) Parent() *Command { return c.parent }
func (c *Command) CommandPath() string {
	if c.parent == nil {
		return c.Name()
	}
	return c.parent.CommandPath() + " " + c.Name()
}

func (c *Command) AddCommand(children ...*Command) {
	for _, child := range children {
		child.parent = c
		c.children = append(c.children, child)
	}
}

func (c *Command) Commands() []*Command {
	result := append([]*Command(nil), c.children...)
	sort.Slice(result, func(i, j int) bool { return result[i].Name() < result[j].Name() })
	return result
}
func (c *Command) Context() context.Context { return context.Background() }
func (c *Command) SetArgs(args []string)    { c.args = append([]string{}, args...) }
func (c *Command) SetOut(w io.Writer)       { c.out = w }
func (c *Command) SetErr(w io.Writer)       { c.errOut = w }
func (c *Command) SetIn(r io.Reader)        { c.in = r }
func (c *Command) OutOrStdout() io.Writer {
	for p := c; p != nil; p = p.parent {
		if p.out != nil {
			return p.out
		}
	}
	return os.Stdout
}

func (c *Command) ErrOrStderr() io.Writer {
	for p := c; p != nil; p = p.parent {
		if p.errOut != nil {
			return p.errOut
		}
	}
	return os.Stderr
}

func (c *Command) InOrStdin() io.Reader {
	for p := c; p != nil; p = p.parent {
		if p.in != nil {
			return p.in
		}
	}
	return os.Stdin
}

func newFlags(name string) *pflag.FlagSet {
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func (c *Command) LocalFlags() *pflag.FlagSet {
	if c.flags == nil {
		c.flags = newFlags(c.Name())
		c.flags.BoolP("help", "h", false, "Show help for this command")
		c.flags.StringP("output", "o", "", "Output format: pretty | json | plain (default: pretty on a terminal, json when piped)")
	}
	return c.flags
}

func (c *Command) PersistentFlags() *pflag.FlagSet {
	if c.persistent == nil {
		c.persistent = newFlags(c.Name())
	}
	return c.persistent
}

func (c *Command) Flags() *pflag.FlagSet {
	fs := c.LocalFlags()
	for p := c; p != nil; p = p.parent {
		if p.persistent != nil {
			fs.AddFlagSet(p.persistent)
		}
	}
	return fs
}
func (c *Command) SetFlagErrorFunc(fn func(*Command, error) error) { c.flagError = fn }
func (c *Command) MarkFlagRequired(name string) error {
	if c.Flags().Lookup(name) == nil {
		return fmt.Errorf("flag --%s is not declared", name)
	}
	c.required = append(c.required, name)
	return nil
}

func (c *Command) MarkFlagsMutuallyExclusive(names ...string) {
	c.exclusive = append(c.exclusive, names)
}
func (c *Command) MarkFlagsOneRequired(names ...string) { c.oneRequired = append(c.oneRequired, names) }

func NoArgs(cmd *Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("unknown command %q for %q\n  see valid commands: %s --help", args[0], cmd.CommandPath(), cmd.CommandPath())
	}
	return nil
}

func ExactArgs(n int) func(*Command, []string) error {
	return func(_ *Command, args []string) error {
		if len(args) != n {
			return fmt.Errorf("accepts %d arg(s), received %d", n, len(args))
		}
		return nil
	}
}

func MaximumNArgs(n int) func(*Command, []string) error {
	return func(_ *Command, args []string) error {
		if len(args) > n {
			return fmt.Errorf("accepts at most %d arg(s), received %d", n, len(args))
		}
		return nil
	}
}

func (c *Command) ValidateArgs(args []string) error {
	if c.Args != nil {
		return c.Args(c, args)
	}
	if len(c.children) > 0 {
		return NoArgs(c, args)
	}
	return nil
}

func (c *Command) child(name string) *Command {
	for _, child := range c.children {
		if child.Name() == name {
			return child
		}
		for _, alias := range child.Aliases {
			if alias == name {
				return child
			}
		}
	}
	return nil
}

func tokenFlag(fs *pflag.FlagSet, token string) *pflag.Flag {
	if strings.HasPrefix(token, "--") {
		name, _, _ := strings.Cut(token[2:], "=")
		return fs.Lookup(name)
	}
	if len(token) > 1 && token[0] == '-' {
		return fs.ShorthandLookup(token[1:2])
	}
	return nil
}

// Route candidates supply flag arity before parsing, so a sibling's short flag
// cannot consume a command name as its value. pflag still owns value conversion.
func flagConsumesNext(fs *pflag.FlagSet, token string) bool {
	if strings.HasPrefix(token, "--") {
		f := tokenFlag(fs, token)
		return f != nil && f.NoOptDefVal == "" && !strings.Contains(token, "=")
	}
	for i := 1; i < len(token); i++ {
		f := fs.ShorthandLookup(token[i : i+1])
		if f == nil {
			return false
		}
		if f.NoOptDefVal == "" {
			return i == len(token)-1
		}
		if i+1 < len(token) && token[i+1] == '=' {
			return false
		}
	}
	return false
}

func (c *Command) Find(args []string) (*Command, []string, error) {
	best, bestRest, depth := c, args, 0
	var visit func(*Command, []*Command)
	visit = func(candidate *Command, path []*Command) {
		matched := 0
		rest := []string{}
		fs := candidate.Flags()
		for i := 0; i < len(args); i++ {
			token := args[i]
			if token == "--" {
				rest = append(rest, args[i:]...)
				break
			}
			if strings.HasPrefix(token, "-") && token != "-" {
				rest = append(rest, token)
				if flagConsumesNext(fs, token) && i+1 < len(args) {
					i++
					rest = append(rest, args[i])
				}
				continue
			}
			if matched < len(path) {
				expected := path[matched]
				if expected.parent.child(token) != expected {
					break
				}
				matched++
			} else {
				rest = append(rest, token)
			}
		}
		if matched == len(path) && matched > depth {
			best, bestRest, depth = candidate, rest, matched
		}
		for _, child := range candidate.children {
			visit(child, append(append([]*Command(nil), path...), child))
		}
	}
	visit(c, nil)
	return best, bestRest, nil
}

func (c *Command) ParseFlags(args []string) error {
	fs := c.Flags()
	if err := fs.Parse(args); err != nil {
		if strings.Contains(err.Error(), "flag needs an argument:") && (strings.HasSuffix(err.Error(), "--output") || strings.HasSuffix(err.Error(), "'o' in -o")) {
			return fmt.Errorf("%w; must be pretty, json, or plain", err)
		}
		for p := c; p != nil; p = p.parent {
			if p.flagError != nil {
				return p.flagError(c, err)
			}
		}
		return err
	}
	if f := fs.Lookup("output"); f != nil && f.Changed {
		switch strings.ToLower(f.Value.String()) {
		case "pretty", "json", "plain":
		default:
			return fmt.Errorf("invalid --output %q: must be pretty, json, or plain", f.Value.String())
		}
	}
	return nil
}

func (c *Command) validateFlags() error {
	fs := c.Flags()
	for _, name := range c.required {
		if !fs.Changed(name) {
			return fmt.Errorf("required flag(s) %q not set", name)
		}
	}
	for _, group := range c.exclusive {
		var found []string
		for _, name := range group {
			if fs.Changed(name) {
				found = append(found, name)
			}
		}
		if len(found) > 1 {
			return fmt.Errorf("flags %s cannot be used together", strings.Join(found, ", "))
		}
	}
	for _, group := range c.oneRequired {
		found := false
		for _, name := range group {
			found = found || fs.Changed(name)
		}
		if !found {
			return fmt.Errorf("at least one of the flags in the group [%s] is required", strings.Join(group, " "))
		}
	}
	return nil
}

func (c *Command) Execute() error {
	args := c.args
	if args == nil {
		args = os.Args[1:]
	}
	if len(args) > 0 && args[0] == "help" {
		target, rest, _ := c.Find(args[1:])
		if err := target.ParseFlags(rest); err != nil {
			return err
		}
		if err := NoArgs(target, target.Flags().Args()); err != nil {
			return err
		}
		return target.Help()
	}
	target, rest, err := c.Find(args)
	if err != nil {
		return err
	}
	if err := target.ParseFlags(rest); err != nil {
		return err
	}
	if target.RunE == nil && len(target.children) > 0 {
		if err := NoArgs(target, target.Flags().Args()); err != nil {
			return err
		}
	}
	if help, _ := target.Flags().GetBool("help"); help {
		return target.Help()
	}
	positional := target.Flags().Args()
	if err := target.ValidateArgs(positional); err != nil {
		return err
	}
	if target.RunE == nil {
		return target.Help()
	}
	if err := target.validateFlags(); err != nil {
		return err
	}
	for p := target; p != nil; p = p.parent {
		if p.PersistentPreRunE != nil {
			if err := p.PersistentPreRunE(target, positional); err != nil {
				return err
			}
			break
		}
	}
	return target.RunE(target, positional)
}

func (c *Command) UsageString() string {
	var b strings.Builder
	suffix := strings.TrimPrefix(c.Use, c.Name())
	if len(c.children) > 0 {
		suffix += " [command]"
	}
	if c.Flags().HasAvailableFlags() {
		suffix += " [flags]"
	}
	fmt.Fprintf(&b, "Usage:\n  %s%s\n", c.CommandPath(), suffix)
	visible := []*Command{}
	for _, child := range c.Commands() {
		if !child.Hidden {
			visible = append(visible, child)
		}
	}
	if len(visible) > 0 {
		b.WriteString("\nCommands:\n")
		for _, child := range visible {
			fmt.Fprintf(&b, "  %-16s %s\n", child.Name(), child.Short)
		}
	}
	if usage := c.Flags().FlagUsages(); usage != "" {
		fmt.Fprintf(&b, "\nFlags:\n%s", usage)
	}
	if len(visible) > 0 {
		fmt.Fprintf(&b, "\nUse \"%s [command] --help\" for more information.\n", c.CommandPath())
	}
	return b.String()
}

func (c *Command) Help() error {
	if c.HelpE != nil {
		return c.HelpE(c)
	}
	_, err := io.WriteString(c.OutOrStdout(), c.HelpText())
	return err
}

// HelpText returns the help document without selecting its output format.
func (c *Command) HelpText() string {
	description := c.Long
	if description == "" {
		description = c.Short
	}
	if description != "" {
		return strings.TrimSpace(description) + "\n\n" + c.UsageString()
	}
	return c.UsageString()
}

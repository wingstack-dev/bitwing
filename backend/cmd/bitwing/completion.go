package main

import (
	"bytes"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"

	"github.com/spf13/pflag"
)

func completionCmd() *cli.Command {
	group := &cli.Command{Use: "completion", Short: "Generate shell completion", Hidden: true}
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		cmd := &cli.Command{
			Use: shell, Short: "Generate completion for " + shell, Args: cli.NoArgs,
			RunE: func(cmd *cli.Command, _ []string) error {
				format, err := cliout.Resolve(cmd)
				if err != nil {
					return err
				}
				var script bytes.Buffer
				if err := writeCompletion(&script, shell, newRootCmd()); err != nil {
					return err
				}
				return cliout.WriteText(cmd.OutOrStdout(), format, "completion", script.String())
			},
		}
		cmd.Flags().Bool("no-descriptions", false, "Disable completion descriptions")
		group.AddCommand(cmd)
	}
	return group
}

type completionPage struct {
	path        string
	words       []string
	values      []string
	transitions map[string]string
}

func completionPages(root *cli.Command) []completionPage {
	var pages []completionPage
	var walk func(*cli.Command, string)
	walk = func(cmd *cli.Command, path string) {
		page := completionPage{path: path, transitions: map[string]string{}}
		seen := map[string]bool{}
		addFlag := func(f *pflag.Flag) {
			if f.Hidden || seen[f.Name] {
				return
			}
			seen[f.Name] = true
			names := []string{"--" + f.Name}
			if f.Shorthand != "" {
				names = append(names, "-"+f.Shorthand)
			}
			page.words = append(page.words, names...)
			if f.NoOptDefVal == "" {
				page.values = append(page.values, names...)
			}
		}
		cmd.Flags().VisitAll(addFlag)
		for ancestor := cmd; ancestor != nil; ancestor = ancestor.Parent() {
			ancestor.PersistentFlags().VisitAll(addFlag)
		}
		if !seen["help"] {
			page.words = append(page.words, "--help", "-h")
		}
		for _, child := range cmd.Commands() {
			if child.Hidden {
				continue
			}
			childPath := strings.TrimSpace(path + " " + child.Name())
			for _, name := range append([]string{child.Name()}, child.Aliases...) {
				page.words = append(page.words, name)
				page.transitions[name] = childPath
			}
		}
		sort.Strings(page.words)
		sort.Strings(page.values)
		pages = append(pages, page)
		for _, child := range cmd.Commands() {
			if !child.Hidden {
				walk(child, strings.TrimSpace(path+" "+child.Name()))
			}
		}
	}
	walk(root, "")
	return pages
}

func completionQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func writeCompletion(w io.Writer, shell string, root *cli.Command) error {
	pages := completionPages(root)
	var out strings.Builder
	switch shell {
	case "bash", "zsh":
		if shell == "zsh" {
			out.WriteString("#compdef bitwing\n")
		}
		out.WriteString("_bitwing() {\n  local path='' word key choices='' skip=0 i\n")
		if shell == "bash" {
			out.WriteString("  local current=\"${COMP_WORDS[COMP_CWORD]}\"\n  for ((i=1; i<COMP_CWORD; i++)); do\n    word=${COMP_WORDS[i]}\n")
		} else {
			out.WriteString("  local current=\"${words[CURRENT]}\"\n  for ((i=2; i<CURRENT; i++)); do\n    word=${words[i]}\n")
		}
		out.WriteString("    if ((skip)); then skip=0; continue; fi\n    [[ $word == -- ]] && return\n    key=\"$path|$word\"\n    case $key in\n")
		for _, page := range pages {
			for _, flag := range page.values {
				fmt.Fprintf(&out, "      %s) skip=1 ;;\n", completionQuote(page.path+"|"+flag))
			}
			names := make([]string, 0, len(page.transitions))
			for name := range page.transitions {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				fmt.Fprintf(&out, "      %s) path=%s ;;\n", completionQuote(page.path+"|"+name), completionQuote(page.transitions[name]))
			}
		}
		out.WriteString("    esac\n  done\n  ((skip)) && return\n  case $path in\n")
		for _, page := range pages {
			fmt.Fprintf(&out, "    %s) choices=%s ;;\n", completionQuote(page.path), completionQuote(strings.Join(page.words, " ")))
		}
		out.WriteString("  esac\n")
		if shell == "bash" {
			out.WriteString("  COMPREPLY=( $(compgen -W \"$choices\" -- \"$current\") )\n}\ncomplete -F _bitwing bitwing\n")
		} else {
			out.WriteString("  compadd -- ${(s: :)choices}\n}\ncompdef _bitwing bitwing\n")
		}
	case "fish":
		out.WriteString("function __bitwing_candidates\n  set -l path ''\n  set -l skip 0\n  set -l tokens (commandline -opc)\n  for word in $tokens[2..-1]\n    if test $skip = 1\n      set skip 0\n      continue\n    end\n    if test \"$word\" = --\n      return\n    end\n    switch \"$path|$word\"\n")
		for _, page := range pages {
			for _, flag := range page.values {
				fmt.Fprintf(&out, "      case %s\n        set skip 1\n", completionQuote(page.path+"|"+flag))
			}
			for _, name := range sortedTransitions(page) {
				fmt.Fprintf(&out, "      case %s\n        set path %s\n", completionQuote(page.path+"|"+name), completionQuote(page.transitions[name]))
			}
		}
		out.WriteString("    end\n  end\n  if test $skip = 1\n    return\n  end\n  switch $path\n")
		for _, page := range pages {
			fmt.Fprintf(&out, "    case %s\n      printf '%%s\\n'", completionQuote(page.path))
			for _, word := range page.words {
				fmt.Fprintf(&out, " %s", completionQuote(word))
			}
			out.WriteString("\n")
		}
		out.WriteString("  end\nend\ncomplete -c bitwing -f -a '(__bitwing_candidates)'\n")
	case "powershell":
		quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		out.WriteString("Register-ArgumentCompleter -Native -CommandName bitwing -ScriptBlock {\n  param($wordToComplete, $commandAst, $cursorPosition)\n  $path = ''; $skip = $false\n  foreach ($element in $commandAst.CommandElements | Select-Object -Skip 1) {\n    if ($element.Extent.EndOffset -ge $cursorPosition) { break }\n    $word = $element.Extent.Text.Trim([char]39, [char]34)\n    if ($skip) { $skip = $false; continue }\n    if ($word -eq '--') { return }\n    switch -CaseSensitive (\"$path|$word\") {\n")
		for _, page := range pages {
			for _, flag := range page.values {
				fmt.Fprintf(&out, "      %s { $skip = $true; break }\n", quote(page.path+"|"+flag))
			}
			for _, name := range sortedTransitions(page) {
				fmt.Fprintf(&out, "      %s { $path = %s; break }\n", quote(page.path+"|"+name), quote(page.transitions[name]))
			}
		}
		out.WriteString("    }\n  }\n  if ($skip) { return }\n  $choices = switch -CaseSensitive ($path) {\n")
		for _, page := range pages {
			fmt.Fprintf(&out, "    %s {", quote(page.path))
			for _, word := range page.words {
				fmt.Fprintf(&out, " %s;", quote(word))
			}
			out.WriteString(" }\n")
		}
		out.WriteString("  }\n  $choices | Where-Object { $_.StartsWith($wordToComplete, [System.StringComparison]::Ordinal) } | ForEach-Object {\n    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)\n  }\n}\n")
	default:
		return fmt.Errorf("unsupported completion shell %q", shell)
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func sortedTransitions(page completionPage) []string {
	names := make([]string, 0, len(page.transitions))
	for name := range page.transitions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

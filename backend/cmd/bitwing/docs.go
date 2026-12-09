package main

import (
	"fmt"
	"io"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/cliout"
	"github.com/wingstack-dev/bitwing/backend/internal/docs"
)

// docsCmd exposes the documentation compiled into this binary. The page slug is
// positional, matching the documentation surface across wing binaries.
func docsCmd() *cli.Command {
	cmd := &cli.Command{
		Use:   "docs [slug]",
		Short: "Read bitwing's documentation, compiled into this binary",
		Long: `The pages are compiled into the binary, so they describe the build you are
running rather than whatever a site last published. The API server serves the
same set at /docs.

With no slug you get the index -- each page's slug, title, and blurb, in every
output mode. Name a slug to read that one page in full.

Examples:
  bitwing docs
  bitwing docs contracts
  bitwing docs -o json`,
		Args: cli.MaximumNArgs(1),
		RunE: func(cmd *cli.Command, args []string) error {
			format, err := cliout.Resolve(cmd)
			if err != nil {
				return err
			}
			if len(args) == 1 {
				return printDocsPage(cmd.OutOrStdout(), args[0], format)
			}
			return listDocsPages(cmd.OutOrStdout(), format)
		},
	}
	return cmd
}

// docsIndexJSON is the exact field set the pretty index renders: a JSON path that re-decides it always decides everything.
type docsIndexJSON struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
	Blurb string `json:"blurb"`
}

func docsIndex(pages []docs.Page) []docsIndexJSON {
	out := make([]docsIndexJSON, 0, len(pages))
	for _, p := range pages {
		out = append(out, docsIndexJSON{Slug: p.Slug, Title: p.Title, Blurb: p.Blurb})
	}
	return out
}

func listDocsPages(out io.Writer, format cliout.Format) error {
	pages := docs.Pages()
	switch format {
	case cliout.JSON:
		return cliout.EmitNDJSON(out, docsIndex(pages))
	case cliout.Plain:
		for _, p := range pages {
			fmt.Fprintln(out, p.Slug)
		}
		return nil
	default:
		fmt.Fprintln(out, cli.Cyan("bitwing docs"))
		for _, p := range pages {
			fmt.Fprintf(out, "  %-12s %s\n", p.Slug, p.Title)
			if p.Blurb != "" {
				fmt.Fprintf(out, "  %-12s %s\n", "", cli.Dim(p.Blurb))
			}
		}
		fmt.Fprintln(out, "\nread one with: bitwing docs <slug>")
		return nil
	}
}

func printDocsPage(out io.Writer, slug string, format cliout.Format) error {
	p, ok := docs.Find(slug)
	if !ok {
		return fmt.Errorf("no manual page %q\n  run: bitwing docs", slug)
	}
	if format == cliout.JSON {
		return cliout.EmitJSON(out, struct {
			Kind  string `json:"kind"`
			Slug  string `json:"slug"`
			Title string `json:"title"`
			Text  string `json:"text"`
		}{"document", p.Slug, p.Title, p.Body})
	}
	fmt.Fprint(out, p.Body)
	return nil
}

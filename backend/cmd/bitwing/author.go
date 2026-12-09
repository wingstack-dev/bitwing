package main

import "github.com/wingstack-dev/bitwing/backend/internal/cli"

func addAuthorFlag(cmd *cli.Command) {
	cmd.Flags().String("author", "", cli.Flag(cli.Optional, "Actor recorded for this operation", "", "$BITWING_AGENT or $USER"))
}

func commandActor(cmd *cli.Command) string {
	if author, _ := cmd.Flags().GetString("author"); author != "" {
		return author
	}
	return actorName()
}

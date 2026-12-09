package main

import (
	"fmt"
	"io"
	"os"

	"github.com/wingstack-dev/bitwing/backend/internal/cli"
)

// addBodyFileFlag registers the companion file flag (e.g. "body-file") that
// pairs with an inline -m/-b flag. Resolve the two with resolveBodyFlag. The
// file form keeps the shell command line free of markdown, backticks, and
// command substitution, so it does not trip a command allowlist or shell guard.
func addBodyFileFlag(cmd *cli.Command, name, help string) {
	cmd.Flags().String(name, "", cli.Flag(cli.Optional, help, "path, or - for stdin", ""))
}

// resolveBodyFlag returns the body from either the already-parsed inlineVal or
// the path in fileName ("-" reads stdin); passing both is an error. File
// content is returned byte-for-byte, trailing newlines included.
func resolveBodyFlag(cmd *cli.Command, inlineName, inlineVal, fileName string) (string, error) {
	path, _ := cmd.Flags().GetString(fileName)
	if path == "" {
		return inlineVal, nil
	}
	if cmd.Flags().Changed(inlineName) {
		return "", fmt.Errorf("pass --%s or --%s, not both", inlineName, fileName)
	}
	var (
		data []byte
		err  error
	)
	if path == "-" {
		data, err = io.ReadAll(cmd.InOrStdin())
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return "", fmt.Errorf("read --%s %q: %w", fileName, path, err)
	}
	return string(data), nil
}

package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/backup"
	"github.com/wingstack-dev/bitwing/backend/internal/bitwingconfig"
	"github.com/wingstack-dev/bitwing/backend/internal/cli"
	"github.com/wingstack-dev/bitwing/backend/internal/ledger"
)

// localOnlyCommands stay on this machine even when the profile routes away.
// The chore scheduler drives host-side liveness from the clock it is given,
// so running it from another machine would let that machine's clock expire
// the host's work.
var localOnlyCommands = []string{"chore scheduler"}

// commandRoutes is decided once per run, before any verb opens the ledger.
var commandRoutes bool

// ledgerCommandRoutes reports whether cmd is a ledger verb the active profile
// may send elsewhere.
func ledgerCommandRoutes(cmd *cli.Command) bool {
	return routesRemotely(cmd) && !remoteBypassed() && !localOnly(cmd)
}

func localOnly(cmd *cli.Command) bool {
	path := ledgerCommandPath(cmd)
	for _, local := range localOnlyCommands {
		if path == local || strings.HasPrefix(path, local+" ") {
			return true
		}
	}
	return false
}

// refuseLocalOnlyWhenRoutedAway stops a local-only ledger verb on a machine
// that routes its ledger elsewhere: against the local file it would read or
// write the wrong ledger and say nothing.
func refuseLocalOnlyWhenRoutedAway(cmd *cli.Command) error {
	if !routesRemotely(cmd) || remoteBypassed() || !localOnly(cmd) {
		return nil
	}
	cfg, err := bitwingconfig.Load()
	if err != nil {
		return err
	}
	remote, err := cfg.HTTPRoute()
	if err != nil || remote == nil {
		return err
	}
	return fmt.Errorf("%s runs on the machine that holds the ledger, and this machine routes ledger commands to %s; "+
		"run it there, or set BITWING_REMOTE=off to use the local file", ledgerCommandPath(cmd), remote.URL)
}

// routedLedgerURL names the remote the current command's ledger verbs go to,
// or "" when they stay on this machine.
func routedLedgerURL() string {
	if !commandRoutes {
		return ""
	}
	cfg, err := bitwingconfig.Load()
	if err != nil {
		return ""
	}
	remote, err := cfg.HTTPRoute()
	if err != nil || remote == nil {
		return ""
	}
	return remote.URL
}

func ledgerCommandPath(cmd *cli.Command) string {
	var parts []string
	for c := cmd; c != nil && c.Parent() != nil; c = c.Parent() {
		parts = append([]string{c.Name()}, parts...)
	}
	return strings.Join(parts, " ")
}

// openLedger is the ledger the current command acts on: the HTTP client when
// the command routes and the profile names a remote, the local file otherwise.
func openLedger(ctx context.Context) (ledger.Ledger, error) {
	return openLedgerRouting(ctx, commandRoutes)
}

// openLedgerRouting opens the profile's remote when routed is true and one is
// named, else the local file. A local command that must still reach the
// ledger's host, such as commit trailer resolution, passes true itself.
func openLedgerRouting(ctx context.Context, routed bool) (ledger.Ledger, error) {
	if routed {
		cfg, err := bitwingconfig.Load()
		if err != nil {
			return nil, err
		}
		remote, err := cfg.HTTPRoute()
		if err != nil {
			return nil, err
		}
		if remote != nil {
			return ledger.NewClient(remote.URL, remoteToken(remote), backup.HostName())
		}
	}
	s, err := openLocalStore(ctx)
	if err != nil {
		return nil, err
	}
	return ledger.NewLocal(s), nil
}

// ledgerRoutesAway answers the server's loop guard. A config that cannot be
// read counts as routing away, so a broken host refuses forwarded operations
// rather than serving them blind.
func ledgerRoutesAway() bool {
	cfg, err := bitwingconfig.Load()
	return err != nil || cfg.RoutesAway()
}

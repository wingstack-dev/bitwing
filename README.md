# Bitwing

Bitwing is a local task ledger for people, agents, and scripts. Track tickets,
group related work, and record findings and delivery evidence in a SQLite
database. Use the CLI for everyday work, the HTTP API for integrations, or the
dashboard to browse and edit the board.

## Prerequisites

- Go 1.26 or later and Git for source builds and repository checks.
- Node.js 22.23.1 and pnpm 10.32.1, the versions used by the dashboard gate.
- ripgrep for `bitwing tools riplace` and its tests.
- Python 3 for CLI tests that exercise an interactive terminal.

The checkout installer also uses Bash, curl, unzip, and either flock or lockf.

## Install

From a checkout of the default branch, run the installer from the repository
root. It installs the CLI into Go's binary directory and builds the dashboard.
Add that binary directory to your `PATH`.

```sh
bash bin/install.sh
```

To install just the CLI from the public Go module, run

```sh
go install github.com/wingstack-dev/bitwing/backend/cmd/bitwing@latest
```

The dashboard uses a source checkout. Start it from that checkout or set
`BITWING_SRC` to its absolute path. Use `bitwing serve start --no-ui` to serve
only the API.

## First use

Run these commands from the source checkout with a fresh ledger. Bitwing stores
configuration and data under `~/.bitwing/`. The first ticket and group in an
empty ledger have keys `BW-1` and `G-1`.

```sh
bitwing init -o pretty
bitwing ticket create -t "Add CSV export" -p P2 -r example-app
bitwing group create -t "Export work"
bitwing group add -g G-1 -t BW-1
bitwing ticket comment -i BW-1 -m "Start with the ticket list."
bitwing ticket status -i BW-1 -s in_flight
bitwing ticket show -i BW-1
bitwing serve start --addr 127.0.0.1:43201 --ui-port 43200
```

Open [the dashboard](http://localhost:43200). Stop it with `bitwing serve stop`.

## Tests

Run from the repository root.

```sh
go -C backend test -p 4 ./...
pnpm --dir frontend install --frozen-lockfile
pnpm --dir frontend test
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for the full gate and browser tests.

## Reference

- `bitwing --help` lists CLI commands. Each subcommand has its own help.
- `bitwing docs` opens an index of the embedded manual. The API also serves it at
  `/docs`.
- The [configuration reference](backend/internal/docs/pages/contracts.md)
  describes local paths, environment variables, and dashboard attribution.
- [VERSIONING.md](VERSIONING.md) describes compatibility and updates.

## Dependencies

The CLI uses `github.com/spf13/pflag` to parse flags and `golang.org/x/term`
to detect terminals. `golang.org/x/sys` supports operating-system process and
file operations. `gopkg.in/yaml.v3` reads the user configuration and
`modernc.org/sqlite` embeds the ledger without a C toolchain.

The pipeline module uses `github.com/sparkwing-dev/sparkwing/sparkwing` for
pipeline definitions, `github.com/sparkwing-dev/sparkwing` for pipeline tests,
`github.com/sparkwing-dev/sparks-core/checks` for check steps, and
`golang.org/x/mod` to inspect Go module versions.

## License

Bitwing is available under the [MIT License](LICENSE).

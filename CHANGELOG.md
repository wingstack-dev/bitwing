# Changelog

## [Unreleased]

- **API** accepts browser writes from its own origin and the configured dashboard port.
- **Dashboard** checks browser write requests against the dashboard's host and port.
- **Landings** `ticket record-landings --repo <path>` records each commit on a branch as `landed-commit` evidence on the tickets its subject or `Tickets:` trailer names, moves triage tickets to `in_flight`, and remembers per repository how far it read.
- **Short close** `ticket status -s done --summary "<sentence>"` closes a P2 or P3 ticket that has recorded evidence and owes no required delivery stage without the full closing report.
- **Bitwing** is available as a local task ledger with a CLI, HTTP API, and dashboard.
- **Install** the CLI from the public Go module at `github.com/wingstack-dev/bitwing/backend`.
- **Dashboard** uses `owner_actor` from the server configuration for attribution.
- **Findings** opens on an empty ledger.
- **Setup** records the enclosing checkout and explains how to start the dashboard when none is configured.
- **Dashboard** loads its data when `serve run` reads the API token from `~/.bitwing/api.token` or `--token`; its requests were refused with 401 before.
- **Dashboard** checks that the frontend belongs to a Bitwing source checkout before starting it.

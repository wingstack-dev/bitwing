# Versioning

Bitwing tracks compatibility by commit. `bitwing version` reports the checkout
revision embedded in a source build. A binary installed by `go install` reports
the module version selected by Go, including a pseudo-version when Go selects
an untagged commit. Use a specific revision to reproduce an installation.

## Supported interfaces

The CLI command names, flags and documented defaults, the user configuration
keys and types, and the HTTP routes and JSON shapes are public interfaces.
Keep existing invocations and configuration working when adding features.
Bitwing migrates its SQLite schema when it opens a ledger. Build the dashboard
from the same revision as the API it uses.

## Changing an interface

Add a bullet under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md) for
every user-facing change. Changes that require callers to modify a command,
configuration file, or API request are breaking. Mark the commit with
Conventional Commits' `!` or a `BREAKING CHANGE:` footer. Mark its changelog
bullet `(Breaking)` and link to a guide in [docs/migrations/](docs/migrations/)
with concrete upgrade steps.

`bitwing update` compares the installed build revision with the target
checkout revision. Before applying a breaking range, it shows the commits and
changelog guidance and prompts for confirmation. Use `--yes` to confirm in an
unattended run.

`bash bin/check-changelog.sh` checks for a new changelog bullet when a covered
surface changes. `bash bin/check-surface.sh` also checks the command-path and
configuration snapshots. Generate them with `bash bin/gen-surface.sh` after
changing command paths or config fields. Removing a path or field or changing
a field type requires a migration guide. Authors mark behavior and HTTP API
breaks because they fall outside the snapshots.

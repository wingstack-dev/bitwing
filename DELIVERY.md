# Delivery

Use the smallest evidence that covers the change. A lead agent owns the decision;
this file is a menu and checklist, not a command that every change must run.

## Xwing workflows

When Xwing is installed, `.xwing-env.yaml` declares dependency setup, local builds, tests,
and foreground execution. Run `xwing app commands` for the available tasks.
`xwing env land` uses the existing repository gate before fast-forwarding and pushing
main, then applies Xwing's default archive retention. Public releases remain
separate. Stateful CLI commands use their normal configuration; use a candidate
launcher when testing isolated tool state.

## Checks

- **Cheap:** format touched Go files and run focused package or command tests,
  for example `cd backend && go test ./internal/work -run Chore` or
  `go test ./cmd/bitwing -run Scheduler`. For frontend-only changes, run the
  affected Node test or `cd frontend && pnpm test` when the set is already small.
- **Boundary-specific:** run `bash bin/check-changelog.sh` for user-facing
  changes and `bash bin/check-surface.sh` for CLI, API, configuration, or stored
  public shapes. Regenerate `.apisnapshot/` when requested.
- **Broad:** `sparkwing run pre-commit` covers both Go modules, dashboard typechecking,
  formatting, changelog/surface drift, build, and lint. Use `pre-push` only for
  concurrency-sensitive or release-boundary work; it adds expensive race,
  vulnerability, dependency, and shell checks.
- **Dashboard dependencies:** both gates install pinned Node and pnpm through
  Sparkwing's lockfile-keyed tool cache, then run `pnpm install --frozen-lockfile`
  when this checkout's dependencies are missing or stale. Typechecking and
  frontend tests fail when their tools cannot run.
- **Lint scope:** both gates filter findings against the merge base with
  `origin/main` when the ref and ancestry are available. Without either, they
  report full-scope lint and pass `--new-from-merge-base=` to golangci-lint.
  All enabled linters still run in every committed Go module. Standing findings
  fail full-scope lint, and execution failures and cancellation fail the gate.
- **Browser:** use the focused browser workflow for UI behavior. Do not require
  a production frontend build or Playwright for an unrelated backend edit.

## Decisions before landing

- **Review:** use an independent reviewer for SQLite migrations, atomic ledger
  operations, contract enforcement, concurrency, destructive recovery, or a
  public CLI/API change. Otherwise record why review was unnecessary.
- **Documentation:** keep README, embedded docs, CLI/API surface snapshots, and
  the UI copy aligned with behavior. Internal-only changes may be not applicable.
- **Changelog:** every user-facing change needs an `[Unreleased]` entry.
  Structural breaks also need the marker and migration guidance required by
  `VERSIONING.md`.
- **Tests:** record the focused evidence selected, or why execution was waived.
  Fixtures must use a temporary database, never the live Bitwing ledger.
- **Release:** branch commits and main landings keep the installed build and
  service state unchanged. `bin/install-hooks.sh` retires Bitwing's managed
  post-commit installer and retains the configured pre-commit gate.
  `BITWING_DEFER_POST_COMMIT_INSTALL=1` also suppresses direct calls to
  `bin/post-commit-install.sh` during a deferred delivery.
  Merging and releasing are separate. After an explicit release
  decision, install the intended main revision with `bitwing update --yes` and
  confirm the reported revision and server health.
- **Independent verification:** exercise the installed CLI/API for user-facing
  changes and the affected dashboard route when UI behavior changed.
  Use an isolated source checkout and ledger for scheduler or install checks.

# bitwing

The durable work ledger for humans and agents, run entirely from one machine.
One SQLite file holds tickets, findings, groups, decisions, delivery contracts,
recurring chores, and optional attribution; one CLI exposes the facts.

## The one rule

Record what needs durable memory. Tickets park ideas, coordinate larger work,
and carry delivery decisions, but they are not permission to change an
artifact. Immediate work may live in the conversation and Git history. The
lead agent chooses the checkout, isolation, checks, review, merge, release, and
verification path according to risk.

## Three surfaces over one database

Everything reads and writes the same file, so the surfaces cannot disagree
about what is true.

- The CLI is the full surface: nothing is reachable only from the browser.
  A command that reports something carries `-o`, and renders pretty on a
  terminal and JSON when piped.
- The API server holds the work ledger over HTTP, plus these pages at `/docs`.
- The dashboard is a browser view of the same ledger, served by a separate
  process that talks to the API.

`bitwing serve start` brings up both servers in the background and prints the
URL of each. `bitwing serve status` reports whether they are running and
whether the daemon is serving the build that is installed.

An open dashboard page follows the ledger rather than re-reading it on a timer.
`GET /api/changes` is a server-sent event stream carrying a token that moves on
every write, including one a `bitwing` command makes in another terminal, and a
page refreshes when the token it holds no longer matches, and never more often
than the cadence a worked page already used. A page whose stream drops falls back
to its own clock, so a refresh is late rather than lost, and it learns on
reconnection about anything that changed while it was away. The server watches
the database over a read-only connection and only while a page is listening.

## Getting oriented

```sh
bitwing info
bitwing inbox
bitwing ticket queue
```

`bitwing info` is the entrypoint: it describes the tool, the database, and
what to run next, without prior knowledge. `--for-agent` emits ephemeral
orientation from the installed binary; do not copy it into repository files.

`bitwing inbox` is the human's cross-board attention view: open decisions,
chore escalations, tickets overdue or due within 7 days, workflow runs in
progress with no event for more than 3 days, and finished work nobody has
eyeballed. Decisions lead, then due tickets with the earliest deadline first,
then stalled runs; the longest wait leads within each other kind.

`bitwing ticket queue` is the work view: what to pick up now, next, and then.

## These docs

The pages are compiled into the binary, so they describe the build that is
running rather than whatever a website last published.

```sh
bitwing docs
bitwing docs overview
bitwing docs -o json
```

With no slug you get the index -- slug, title, and blurb per page, in every
output mode. Name a slug to read that page in full. The API server serves the
same set at `/docs`.

- Working the board -- human-led work shapes, explicit evidence, and lightweight groups.
- Contracts -- paths, environment variables, output formats, and exit codes.

## Working from a second machine

The ledger stays one file on one machine. Another machine runs the same CLI
as a client: `bitwing remote set --url <url> --token <token>` sends each
ledger verb to that host's API as one authenticated HTTP request, carrying
the caller's `BITWING_AGENT` and `BITWING_HOLDER`, and the verb's whole store
sequence runs on the host in one process. Commands that act on the client
itself (`tools`, `serve`, `backup`, `config`, `update`, `version`, `docs`,
`init`, `remote`) stay local, and so does `chore scheduler`, which drives
host-side liveness from its own clock. `bitwing remote status` shows the URL,
whether it answers, and whether the two builds match. `bitwing serve start`
runs the dashboard here against a loopback proxy that forwards to the host's
API with the token, and `serve status`, `stop`, and `restart` manage it like
a local daemon. `BITWING_REMOTE=off` or `--db` starts a local server instead.
`bitwing tools git commit` resolves its ticket and group trailers on the host.

`bitwing config show` identifies the effective ledger profile and its remote URL
or local database path. `BITWING_REMOTE=off` and `BITWING_DB` select the local
ledger, using the same routing overrides as `info`. Backup settings describe
this machine's local backups.
Showing a remote configuration does not open a local ledger. Use
`bitwing remote status -o json` to check reachability and installed revisions,
`bitwing profile list -o json` to find broken inactive profiles, and
`bitwing serve status -o json` on the owner to distinguish a stopped API from
a broken network route. These commands do not install updates or move ownership.

## Moving the ledger between machines

When the host is not always on, the ledger moves through the offsite
snapshot. `bitwing profile set --name desktop --url <url> --token <token>`
names a machine once; `local` is always this machine. The first line of
`~/.bitwing/config.yaml` names the profile in use, and
`bitwing profile use <name>` changes it. On the machine giving the ledger up,
`bitwing switch --profile desktop` stops the server, routes ledger commands
to the desktop, then releases the ledger and uploads its snapshot, so no
command here can write after the snapshot. On the desktop,
`bitwing switch --profile local` stops any server or proxy, runs
`bitwing backup pull`, clears routing, and starts the server. Pull fetches the
stable `latest.db` alias every upload ships with the configured
`backup.download_command`, keeps it as a normal snapshot, and refuses to
install it over ledger activity newer than the snapshot unless `--force`,
which snapshots the discarded ledger first, or `--keep-local`, which claims
the newer local ledger instead when nobody else holds the offsite one.
The ledger records its holder in its own settings, so the snapshot carries
it: a handoff marks the ledger released before snapshotting, and a take
refuses a snapshot another machine still holds unless `--force`, then records
the taker as holder. A plain `bitwing backup run` claims an unmarked ledger
and never uploads a snapshot of a ledger this machine released or another
holds. Two machines routing at each other, the state between a handoff and the
take, is refused as a routing loop that names the way out. The
dashboard's sidebar names the machine holding the ledger it shows. Switch on the machine giving the ledger up before taking
it elsewhere, so the snapshot carries its last writes and its release. `bitwing profile list` marks the profile in
use, and switching to it runs nothing.

## Where state lives

One file is the whole system: `~/.bitwing/bitwing.db`. Back it up and the
board, its history, and every delivery record come with it.
`bitwing backup run` takes a snapshot on demand and a running server snapshots
daily. Bitwing's repository declares a Sparkwing schedule named `backup` that
runs `bitwing backup run --due` hourly. Arm it on the ledger host with
`sparkwing schedules install -C <bitwing checkout> --schedule backup`.
If Sparkwing owns backups on a server host, use
`bitwing serve run --no-scheduled-backups` to give it sole ownership.
A configured upload command ships primary-ledger snapshots offsite.

The primary ledger keeps `~/.bitwing/backups`. A custom database selected with
`--db` or `BITWING_DB` keeps snapshots in `<resolved-database-path>.backups`.
Symlink aliases share the same directory. Each database has its own retention
and due checks. `bitwing backup list --db <path>` lists the selected lineage.
Custom backups stay local because the configured upload and `latest.db` belong
to the primary ledger. An explicit `bitwing backup pull --db <path>` imports the
configured offsite snapshot into that file and keeps staging and rescue copies
in its backup directory. Existing mixed snapshots are never moved automatically.

## Build identity and local updates

`bitwing version` reports the executing CLI build with local source and caller
project context. Its existing build fields remain available in JSON.
`bitwing update --check` is read-only: it never fetches, creates a checkout,
installs, migrates application state or contacts a service. It compares against
`--dir`, then `BITWING_SRC`, then `source_dir` in the user config, then the enclosing Bitwing checkout.

Check outcomes are `current`, `update_available`, `ahead`, `diverged` or `unknown`.
Exit 0 means current/ahead, 1 means update available, and 2 means unknown,
diverged or invalid input. Dirty, filtered, hidden-index, partial/shallow or
replacement history cannot establish a clean match. The result says why.
Nothing here establishes remote freshness.

The check emits a compact `update_check` record with installed and available
identities. A real update emits an `update` record with measured before/after
identities and status `updated`, `current` or `declined`. Missing native metadata
stays omitted with a reason. Plain output is an identity, or the check status.
Both `-o` and `--output` select pretty, json or plain. Check mode rejects action
flags; use `update --pull` separately when a source refresh is intended.

Version identifies the invoking executable. Update and its check target the native
Go installation destination, which can differ: nonempty `GOBIN`, Go environment
configuration, then `GOPATH`/the standard home fallback when the Go distribution
is known. Check mode reads those facts without running Go. An opaque wrapper or
unreadable configuration reports unknown. A confirmed missing target with a
known source reports update_available. Actual updates pin the resolved destination
across temporary revision builds and read before/after metadata from that file.

## Server lifecycle

The API and loopback proxy reject state-changing browser requests with a foreign
`Origin` or `Sec-Fetch-Site: cross-site`. They accept the API's own origin and
HTTP origins on `localhost`, `127.0.0.1`, and `[::1]` at the configured dashboard port.
When bound to loopback, both reads and writes require one of those loopback
names in `Host`, with the listening port. CLI requests need no browser headers.
Non-loopback listeners still accept remote hosts and require the bearer token.
Both servers set a 10-second request-header timeout and a 1 MiB request-body
limit, including streamed bodies.

`serve start` leaves an existing server unchanged, including an unhealthy server
or one using different options or code. Use `serve restart` to replace it with
the current binary and its recorded effective options. Restart while stopped
starts with the same defaults as `serve start`.
When the server is the main process of a systemd user service, restart and
`bitwing update` restart that unit with `systemctl --user` and wait for its new
process to become ready, so the unit stays active. The unit then supplies the
executable and startup settings, so `update` reports the build the restarted
server answers with and warns when it differs from the one just installed.
They refuse to stop a server inside a user service that `systemctl --user`
cannot describe, because the unit would stay down.
Restart takes no startup overrides; use explicit stop/start for new settings. `serve stop` waits up to five seconds for graceful shutdown and reports
a failure if the process remains; it never force-kills an unverified process.

Start, stop, restart and status accept `-o` / `--output pretty|json|plain`.
Pipes receive one compact `kind: service` JSON record with outcome, state,
ownership, API/UI endpoints, readiness, log path and build comparison. Plain
prints the state word. Pretty puts URLs first. `already_running` exits zero
because the existing process was retained, even when readiness is `not_ready`.
Stopped status exits 1; unknown ownership, failed readiness on a fresh start,
and other lifecycle errors exit 2. An opaque live PID is not proof of a server:
Bitwing reports uncertainty and leaves it alone.

Build comparison is `match`, `different` or `unknown`, based on the actual
running and installed artifact SHA256 values. Matching dirty revisions do not
prove equality, and a difference does not claim which build is newer. Linux can
read the running image after its pathname is replaced; other platforms report
unknown when the running artifact cannot be established. Old unverified process
records may require operator inspection before stop or restart.

`serve logs` defaults to the last 40 records; `--limit N` selects another finite
tail and `--follow` streams appended records. JSON emits one `kind: log` record
per line. Empty logs emit no records. A tail reads at most 1 MiB and rejects a
record over 64 KiB; the error names the full log for direct inspection. Help,
status, logs and invalid arguments do not migrate state or prune old records.

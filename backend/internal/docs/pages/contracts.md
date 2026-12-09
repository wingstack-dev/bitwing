# Contracts

What a script can rely on: where state lives, which environment variables the
binary reads, what the API answers, and what an exit code means.

## Output

Every command accepts `-o` and `--output` with `pretty`, `json`, or `plain`.
The default is pretty when stdout is a terminal and JSON when piped. Explicit
modes win, including `-o=json` and `--output=json`. Missing, empty, and unknown
modes fail before any action, including help.

JSON is newline-delimited: each nonempty stdout line is one complete compact
object, including a single report or mutation result. Lists have one object per
record and no enclosing array. Empty lists emit no records. A caller can use
`bitwing ticket list -o json | head -5` to retain five complete records.
Diagnostics and progress go to stderr. Config and utility results go to stdout.

A listing carries selection metadata. Ticket and finding bodies, chore prompts,
extension payloads, and workflow or delivery-profile definitions belong to selected
detail commands. Group trees omit descriptions and nested ticket bodies. Use
`group show`, `ticket ext get`, or `chore outcomes --run` for selected content.
`bitwing docs` lists slug, title, and blurb. `bitwing docs <slug>` returns the page.
Some listings include a typed summary with counts or continuation facts. Read
`kind` to distinguish it from a record.

Help is `{"kind":"help","text":"..."}` in JSON mode. Agent orientation,
selected docs, ticket scaffolds, and exports use `kind: document` and `text`.
Selected docs also include `slug` and `title`. Completion scripts use
`kind: completion`. Finite Git search views use `kind: git`. Their text has no
terminal escape sequences. Pretty and plain return the text itself.

Use explicit plain mode before sourcing a completion script or saving an export:

```sh
bitwing completion bash --output plain > bitwing-completion.bash
bitwing ticket export --format yaml --output plain > tickets.yaml
bitwing info --for-agent --output plain
```

`serve run` forwards foreground subprocess output, so it runs in plain mode. An
unset `--output` selects plain, so a service manager needs no flag; `json` and
`pretty` fail before the server starts. `serve logs` emits ordered log
records in JSON and raw log text in plain mode.

Plain prints the primary value, one per line. Tickets and groups print their key,
profiles print their name, workflow definitions print `key@version`, stages and
evidence print their ID, Git commits and sync results print the commit SHA,
branches print their name, listening ports print the port, and killed listeners
print the PID. Config prints the effective profile, init prints the source
checkout, and riplace prints changed or matched paths. A text or artifact command
prints its content.

## Flag parsing and discovery

Short and long flags accept separate or attached values, including `-o json`,
`--output=json`, and `-o=json`. Flags can appear before or after command names;
`--` ends flag and command parsing. Boolean flags accept explicit `=false`.
Repeated list flags retain their declared array or comma-separated semantics.
An explicit empty output value fails before any action, including help.

Bare command groups show their own help. An unknown command or flag fails.
`bitwing tools resolve --path "ticket show"` checks whether a route exists.
`bitwing completion bash --output plain` generates a sourceable shell script.
The `zsh`, `fish`, and `powershell` leaves use the same output contract and
declarations as help and dispatch.

## Exit codes

The binary exits `0` on success and nonzero on failure, with diagnostics on
stderr. Ordinary failures exit `1`. Service commands use `2` for an operational
error or unknown ownership. Update checks use `1` for an available update and
`2` for an unknown or diverged comparison. Check the selected command's help
for its status contract.

## Paths

| What | Where |
|---|---|
| The whole board | `~/.bitwing/bitwing.db` |
| User configuration | `~/.bitwing/config.yaml` |
| Database snapshots | `~/.bitwing/backups/` |
| Server pid, log, and options | `~/.bitwing/serve.pid`, `serve.log`, `serve.json` |
| Server bearer token, read when `--token` and `BITWING_API_TOKEN` are unset | `~/.bitwing/api.token` |

## Dashboard attribution

Set `owner_actor` in `~/.bitwing/config.yaml` to choose the actor recorded for
dashboard actions that carry an owner identity. It also pre-fills the comment
author field. An unset field uses the server process's `BITWING_AGENT`, then
`USER`, then `unknown`. Run `bitwing serve restart` after changing the setting.

## Environment variables

These name where things live or who is acting. Each one is read by the code;
none of them is required.

| Variable | Effect |
|---|---|
| `BITWING_DB` | A literal filesystem path, replacing `~/.bitwing/bitwing.db`. Characters such as `#`, `?`, and `%` belong to the filename, not SQLite URI options. Relative paths resolve from the current working directory. Ledger access and backup operations use the same encoding. Setting it also pins the command to that file when a remote is configured. |
| `BITWING_REMOTE` | Set to exactly `off` to run one ledger command against the local database when the selected profile would otherwise route it to a remote. |
| `BITWING_LEDGER_TOKEN` | The bearer token an `http` profile sends when `profiles.<name>.http.token` is empty, so the credential can stay out of `~/.bitwing/config.yaml`. |
| `BITWING_AGENT` | The actor name recorded on comments and ticket changes unless `--author` overrides it. Unset, `USER` is used; with neither, the actor is `unknown`. |
| `USER` | The actor name when `BITWING_AGENT` is unset. |
| `BITWING_HOLDER` | The opaque id this caller holds chore runs under. bitwing compares it and never reads it, so set it to something unique per concurrent lane and two lanes of one identity refuse each other. Unset, the actor name is used. |
| `BITWING_API_TOKEN` | The bearer token the API server requires on every route. `--token` on `serve` takes precedence. |
| `BITWING_SRC` | Overrides `source_dir` for updates and dashboard builds. |
| `BITWING_INSTALL_LOCK_DIR` | Overrides the base path of the shared global-binary install lock. The kernel advisory lock uses its `.guard` sibling and is released automatically when an owner exits. Intended for isolated tests; unset, the base sits beside the resolved `bitwing` binary. |
| `BITWING_INSTALL_LOCK_HELD` | Internal marker inherited by a process while its parent holds the install lock. |
| `BITWING_INSTALL_LOCK_TIMEOUT_TICKS` | Bounds acquisition in 50 ms ticks; the default is two minutes. Intended for deterministic failure tests and recovery tooling. |
| `GIT_SSH_COMMAND` | Read, never written. When an agent harness points it at a loopback proxy that turns out to reject connections, the commands below refuse rather than fail as a credentials error. See "Git over ssh in a sandboxed session". |
| `BITWING_SKIP_SANDBOX_PROXY_CHECK` | Set to anything to skip that refusal and let git fail on its own. |
| `GOBIN`, `GOPATH` | Native Go install destination inputs. Update checks read them and known Go configuration without executing Go; a confirmed missing target is update available, and an uncertain destination is unknown. |
| `GOENV`, `GOROOT` | Select the Go user/distribution configuration inspected for install destination defaults. Opaque wrappers or unreadable configuration remain unknown in a read-only check. |
| `GIT_GRAFT_FILE` | A custom grafted history makes the local update comparison unknown; the checker does not use grafts to infer ancestry. |
| `LOG_LEVEL` | The server's log threshold. An unparseable value leaves the default in place. |
| `NO_COLOR` | Any nonempty value disables terminal colors. Colors otherwise require stdout to be a terminal and `TERM` not to be `dumb`. |
| `TERM` | `dumb` disables terminal colors on every platform. On Windows, values containing `xterm` or `cygwin` also select interactive output when stdout is a pipe. |
| `TERM_PROGRAM`, `MSYSTEM` | Windows-only hints for interactive output when stdout is a pipe: `TERM_PROGRAM=mintty` or a nonempty `MSYSTEM`. These hints do not enable terminal colors without a terminal. |

## Git over ssh in a sandboxed session

An agent harness that sandboxes a session gives it no direct network egress and
hands it a loopback proxy instead, wiring git to that proxy through
`GIT_SSH_COMMAND=ssh -o ProxyCommand='nc -X 5 -x localhost:<port> %h %p'`.
`nc -X 5` offers SOCKS5 with no credentials. When the proxy requires them the
handshake fails before ssh sends a byte, and git reports:

```
nc: authentication method negotiation failed
Connection closed by UNKNOWN port 65535
fatal: Could not read from remote repository.
Please make sure you have the correct access rights
```

Read that at face value and you will spend hours on the ssh key, the ssh agent
and the remote URL. None of them is the problem. The connection dies in the
proxy, and git has nothing better to say about a ProxyCommand that hung up.

Two things follow, and they are worth knowing before you debug:

- **Unsetting `GIT_SSH_COMMAND` does not help.** The sandbox blocks direct DNS
  too, so ssh then fails to resolve the host instead. The proxy is the only way
  out, which is why bitwing does not quietly bypass it.
- **Switching the remote to https does not help either**, where a global
  `url.<ssh>.insteadOf https://github.com/` rewrites it straight back to ssh.
Commands that reach a remote probe the configured proxy rather than assuming it
is broken, so a session whose proxy works is never refused and a local origin is
never refused.

The fix is to re-run the command outside the sandbox. In Claude Code that is the
Bash tool's `dangerouslyDisableSandbox` option. `BITWING_SKIP_SANDBOX_PROXY_CHECK`
suppresses the refusal if you want git's own error instead.

A genuine credentials failure is untouched by all of this: `Permission denied
(publickey)` still reports as itself, in a sandboxed session as much as anywhere.

## The API server

`bitwing serve start` binds the API on `127.0.0.1:3201` by default and starts
the dashboard on port 3200 as a separate process. `bitwing serve status`
prints both URLs and reports whether the running daemon is serving the build
that is currently installed.

| Route | Answer |
|---|---|
| `GET /healthz` | `{"status":"ok"}` once the server is up. |
| `GET /version` | The running daemon's build stamp: PID, commit, build time, dirty flag, Go version. |
| `GET /docs` | This documentation set: an index, and one page at `/docs?p=<slug>`. An unknown slug is a 404. |
| `/api/work/...` | The work ledger: tickets, groups, findings (including friction at `/findings?kind=friction`), chore definitions and their runs, activity, and delivery contracts. |

Chore integrations use `GET`, `POST /api/work/chore-definitions`,
`GET /api/work/chore-definitions/{name}`,
`POST /api/work/chore-definitions/{name}/claim`, and
`GET /api/work/chore-runs`. A claim body carries an opaque `holder`.
`GET /api/work/chore-runs/{id}/outcome` returns the versioned envelope to fill;
`POST /api/work/chore-runs/{id}/deliver` atomically accepts it.
Chore definitions default `enabled` to true when the field is omitted; send
`"enabled": false` to register a disabled definition.

Binding beyond loopback is refused unless a token is set, so the API is never
reachable off-host without a credential. When a token is set it gates every
route, `/docs` included.

## The staleness nudge

bitwing installs from a local source checkout, so the binary on `PATH` is only
current until the next merge lands. After a command succeeds, bitwing compares
its own build commit against the HEAD of the configured checkout and prints
one line to stderr when the binary is behind. It goes to stderr so it never
corrupts JSON on stdout, and it never rebuilds anything itself.

The checkout it compares against is `source_dir` in `~/.bitwing/config.yaml`.
Set a checkout path there to enable the nudge.

The nudge is silent when:

- the command was `update`, `version`, `serve`, `completion`, `help`,
  or a bare `bitwing`;
- the binary carries no VCS stamp, which is what a build made outside a git
  checkout produces;
- the build is marked dirty, meaning someone is actively developing against
  that checkout;
- the checkout cannot be read, or does not contain the binary's commit;
- the binary is current or ahead of the checkout;
- `source_dir` is unset or empty, or Bitwing cannot read the configuration.

`bitwing version` reports the installed build, and `bitwing update` rebuilds
and reinstalls from the checkout.

## Attribution and command errors

Commands that record an actor accept `--author`. Resolution order is `--author`,
`BITWING_AGENT`, `USER`, then `unknown`. This includes reports, comments, status transitions,
group membership changes, escalation decisions, and similar ledger writes.
`ticket create --author` attributes its group-membership event when `--group`
is supplied. A ticket has no separate creator field. `ticket ack` stores only
a timestamp, so it has no author override. Holder and authorization flags name
separate roles and keep their own meaning.

A command group without a default action shows help when called on its own.
An unknown subcommand fails and names the help command that lists valid choices.

## Snapshot validation

Restore and snapshot verification reject zero-byte snapshot files before opening
SQLite. A refused restore leaves the destination database and its sidecar files
unchanged and does not create a missing destination directory. Nonempty
snapshots must pass SQLite's integrity check. Bitwing-specific tables are not
required.

## Service result contract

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

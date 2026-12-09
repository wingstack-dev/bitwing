# CLI implementation

Bitwing declares routes in `backend/cmd/bitwing`. `internal/cli.Command` keeps
route metadata beside each handler and uses pflag with errors returned to the
entry point. A pre-scan resolves command names using the selected route's flag
arity. It preserves repeated values, short-flag clusters, inherited Git flags,
and the `--` boundary. Parser validation precedes configuration migration, remote
routing, and the handler.

Help, completion, command discovery and documentation checks read those
declarations directly.
`.apisnapshot/cli.txt` is the generated inventory, including aliases and hidden
routes. `bash bin/gen-surface.sh` regenerates it; `bash bin/check-surface.sh`
checks it against the running source.

The parser follows Sparkwing's pflag approach. Explicit output validation before
an action follows the native sibling parsers. Each command flag set supplies `-o`/`--output`. Output defaults to pretty on a terminal and compact JSON in
pipes. Lists use NDJSON. Help, completion and documents use typed text records
in JSON mode and raw text in plain mode. See [the output contract](../backend/internal/docs/pages/contracts.md#output).

The update command selects the native install destination before building.
Installer helpers receive that destination explicitly so a temporary checkout
cannot select a different binary location.

Run these parser, discovery, isolated-ledger, subprocess, and PTY checks from
the repository root:

```sh
go -C backend test ./internal/cli ./internal/cliout ./cmd/bitwing
```
The PTY test requires ripgrep and Python 3. Completion executes Bash and Zsh where installed;
Fish and PowerShell syntax checks require their respective shells.

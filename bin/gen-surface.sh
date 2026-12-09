#!/usr/bin/env bash
# Regenerate the checked-in surface snapshot under .apisnapshot/ and commit it
# alongside the surface change. See VERSIONING.md and bin/check-surface.sh.
#
# Two generators: cmd/surface reflects the config shape, while the command paths
# come from the binary, the only thing that knows what it dispatches. `-o plain`
# is explicit because the output canon would otherwise emit JSON into a pipe.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

mkdir -p .apisnapshot
go -C "$ROOT/backend" run ./cmd/surface "$ROOT/.apisnapshot"

# A temp file so a failed build leaves the committed snapshot alone.
cli_tmp="$ROOT/.apisnapshot/cli.txt.tmp"
go -C "$ROOT/backend" run ./cmd/bitwing tools surface -o plain >"$cli_tmp"
mv "$cli_tmp" "$ROOT/.apisnapshot/cli.txt"

echo "Wrote surface snapshot to .apisnapshot/"

#!/usr/bin/env bash
# Install everything this repo runs: the bitwing binary into GOBIN, the dashboard's
# production bundle into frontend/.next, and the repository gates.
set -euo pipefail

SCRIPT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ROOT="$(bash "$SCRIPT_ROOT/bin/current-main-root.sh")"

bash "$ROOT/bin/install-bitwing.sh"
bash "$ROOT/bin/build-frontend.sh" "$@"
bash "$ROOT/bin/sync-vulndb.sh"
if command -v sparkwing >/dev/null 2>&1; then
  bash "$ROOT/bin/install-hooks.sh"
else
  echo "Sparkwing is unavailable. Skipping repository hook installation."
fi

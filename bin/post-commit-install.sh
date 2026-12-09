#!/usr/bin/env bash
set -euo pipefail

# Installing here would make an unpublished binary live: serialized merge
# children commit before their parent has settled the queue head. The drain runs
# the same install once the push and ledger transaction both succeed.
if [ "${BITWING_DEFER_POST_COMMIT_INSTALL:-}" = "1" ]; then
  exit 0
fi

SCRIPT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAIN_ROOT="$(bash "$SCRIPT_ROOT/bin/current-main-root.sh")"

if [ -n "${BITWING_INSTALL_LOCK_DIR:-}" ]; then
  LOCK_DIR="$BITWING_INSTALL_LOCK_DIR"
else
  BIN_DIR="${GOBIN:-$(go env GOBIN)}"
  if [ -z "$BIN_DIR" ]; then
    BIN_DIR="$(go env GOPATH | cut -d: -f1)/bin"
  fi
  LOCK_DIR="$BIN_DIR/.bitwing-install.lock"
fi

if [ "${BITWING_INSTALL_LOCK_HELD:-}" != "$LOCK_DIR" ]; then
  exec bash "$SCRIPT_ROOT/bin/with-install-lock.sh" "$LOCK_DIR" \
    bash "$SCRIPT_ROOT/bin/post-commit-install.sh"
fi

cd "$MAIN_ROOT"
sparkwing run install

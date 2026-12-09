#!/usr/bin/env bash
set -euo pipefail

SCRIPT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MAIN_ROOT="${1:-}"
if [ -z "$MAIN_ROOT" ]; then
  MAIN_ROOT="$(bash "$SCRIPT_ROOT/bin/current-main-root.sh")"
fi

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
    bash "$SCRIPT_ROOT/bin/install-bitwing.sh" "$@"
fi

if [ -n "${1:-}" ]; then
  if [[ "$MAIN_ROOT" != /* || ! -d "$MAIN_ROOT" || ! -e "$MAIN_ROOT/.git" || ! "${2:-}" =~ ^[0-9a-f]{40}$ ]]; then
    echo "bitwing install: explicit main source needs an absolute existing checkout and run SHA" >&2
    exit 1
  fi
  branch="$(git -C "$MAIN_ROOT" symbolic-ref -q HEAD)"
  revision="$(git -C "$MAIN_ROOT" rev-parse --verify HEAD)"
  origin="$(git -C "$MAIN_ROOT" rev-parse --verify refs/remotes/origin/main)"
  status="$(git -C "$MAIN_ROOT" status --porcelain --untracked-files=all)"
  if [[ "$branch" != refs/heads/main || "$revision" != "$2" || "$origin" != "$2" || -n "$status" ]]; then
    echo "bitwing install: explicit source must be clean main with HEAD = run SHA = origin/main" >&2
    exit 1
  fi
fi

go -C "$MAIN_ROOT/backend" install ./cmd/bitwing
revision="$(git -C "$MAIN_ROOT" rev-parse HEAD)"
echo "bitwing installed from main ${revision:0:12}"

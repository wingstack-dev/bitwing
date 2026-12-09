#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -lt 2 ]; then
  echo "usage: with-install-lock.sh <lock-path> <command> [args...]" >&2
  exit 2
fi

lock_path="$1"
shift
lock_file="${lock_path}.guard"
mkdir -p "$(dirname "$lock_file")"

ticks="${BITWING_INSTALL_LOCK_TIMEOUT_TICKS:-2400}"
if ! [[ "$ticks" =~ ^[0-9]+$ ]]; then
  ticks=2400
fi
# The timeout contract is in 50 ms ticks; lockf and flock take seconds, so round up.
timeout_seconds=$(((ticks + 19) / 20))

export BITWING_INSTALL_LOCK_HELD="$lock_path"
export BITWING_INSTALL_LOCK_OWNER="$$"

if command -v flock >/dev/null 2>&1; then
  exec flock -w "$timeout_seconds" "$lock_file" "$@"
fi
if command -v lockf >/dev/null 2>&1; then
  exec lockf -t "$timeout_seconds" "$lock_file" "$@"
fi

echo "bitwing install: neither flock nor lockf is available" >&2
exit 1

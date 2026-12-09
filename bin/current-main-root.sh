#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

git -C "$ROOT" worktree list --porcelain | awk '
  $1 == "worktree" { worktree = substr($0, length($1) + 2) }
  $1 == "branch" && $2 == "refs/heads/main" { print worktree; found = 1; exit }
  END { if (!found) exit 1 }
' || {
  echo "bitwing install: no checked-out main worktree found for $ROOT" >&2
  exit 1
}

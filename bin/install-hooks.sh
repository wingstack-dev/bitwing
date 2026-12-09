#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# Resolved on demand: a successful gate install moves core.hooksPath into the
# repository, and before that it may still name a global hooks directory.
hooks_dir() {
  git -C "$ROOT" rev-parse --path-format=absolute --git-path hooks
}

managed_hook() {
  local name="$1"
  local pipeline="$2"
  local path
  path="$(hooks_dir)/$name"
  test -x "$path" &&
    grep -Fq "Installed by sparkwing" "$path" &&
    grep -Eq "sparkwing run '?$pipeline'?( |$)" "$path"
}

# Commits settle engineering work. Only an explicit release installs a build.
HOOKS_DIR="$(hooks_dir)"
if [ -f "$HOOKS_DIR/post-commit" ] &&
  grep -Fq "Installed by sparkwing" "$HOOKS_DIR/post-commit" &&
  grep -Fq "Bitwing main-only serialized install" "$HOOKS_DIR/post-commit"; then
  rm "$HOOKS_DIR/post-commit"
fi

if managed_hook pre-commit pre-commit; then
  echo "repository gates current"
  exit 0
fi

env -C "$ROOT" sparkwing pipeline hooks install

# The installer can reject a proof with a successful exit status.
if ! managed_hook pre-commit pre-commit; then
  echo "install-hooks: the pre-commit gate was not armed" >&2
  exit 1
fi

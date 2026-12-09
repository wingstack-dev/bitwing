#!/usr/bin/env bash
# Build the dashboard's production bundle into frontend/.next, installing the
# frontend's dependencies first when they are missing or behind the lockfile.
# Skipped when .next is a production build newer than every source file; pass
# --force to rebuild regardless.
set -euo pipefail

# The package manager compares the directory it is pointed at with the physical
# cwd. macOS exposes /var as a symlink to /private/var, so disposable update
# checkouts otherwise look like two projects with two dependency trees.
ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
FRONTEND="$ROOT/frontend"

force=0
if [[ "${1:-}" == "--force" ]]; then
  force=1
fi

err() {
  echo "build-frontend: $*" >&2
}

if [[ ! -f "$FRONTEND/package.json" ]]; then
  err "no frontend at $FRONTEND"
  exit 1
fi

if ! command -v pnpm >/dev/null 2>&1; then
  err "pnpm is not on PATH; install pnpm to build the dashboard"
  exit 1
fi

# `next build` writes BUILD_ID last, so its mtime marks when assets finished.
stamp="$FRONTEND/.next/BUILD_ID"

# Next inlines NEXT_PUBLIC_* at build time, so record which API address this
# build carries. The default must be spelled exactly as `defaultServeAddr` in
# the backend, because the stamp is compared as a string: `localhost` here and
# `127.0.0.1` there would make each side rebuild the other's build forever.
API_BASE="${NEXT_PUBLIC_API_BASE_URL:-http://127.0.0.1:3201}"
export NEXT_PUBLIC_API_BASE_URL="$API_BASE"
api_stamp="$FRONTEND/.next/BITWING_API_BASE"

# `next dev` writes its chunks here and `next build` never creates the
# directory: it is the only signal that .next is a development tree, because a
# dev server watching .next leaves BUILD_ID and the stamp saying production.
dev_assets="$FRONTEND/.next/static/development"

# node_modules and .next are excluded: one is an input only through the
# lockfile, the other is the output.
sources=(
  "$FRONTEND/app"
  "$FRONTEND/components"
  "$FRONTEND/lib"
  "$FRONTEND/public"
  "$FRONTEND/middleware.ts"
  "$FRONTEND/next.config.ts"
  "$FRONTEND/tsconfig.json"
  "$FRONTEND/package.json"
  "$FRONTEND/pnpm-lock.yaml"
  "$FRONTEND/pnpm-workspace.yaml"
)

stale() {
  if [[ ! -f "$stamp" || ! -f "$api_stamp" ]]; then
    return 0
  fi
  if [[ -d "$dev_assets" ]]; then
    return 0
  fi
  if [[ "$(<"$api_stamp")" != "$API_BASE" ]]; then
    return 0
  fi
  local found
  found="$(find "${sources[@]}" -newer "$stamp" -print -quit 2>/dev/null || true)"
  [[ -n "$found" ]]
}

if [[ ! -x "$FRONTEND/node_modules/.bin/next" ]] ||
  [[ "$FRONTEND/pnpm-lock.yaml" -nt "$FRONTEND/node_modules" ]]; then
  echo "build-frontend: installing dependencies"
  pnpm --dir "$FRONTEND" install --frozen-lockfile --prefer-offline
fi

if [[ $force -eq 0 ]] && ! stale; then
  echo "build-frontend: production build is current"
  exit 0
fi

if [[ -d "$dev_assets" ]]; then
  # Only this directory goes: .next/cache is what makes the recovery build
  # seconds instead of minutes, and `next build` keeps it.
  echo "build-frontend: $dev_assets exists, so .next is a development tree; rebuilding"
  rm -rf "$dev_assets"
fi

echo "build-frontend: building production assets for API $API_BASE"
pnpm --dir "$FRONTEND" run build
echo "$API_BASE" >"$api_stamp"

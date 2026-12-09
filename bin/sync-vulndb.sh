#!/usr/bin/env bash
set -euo pipefail

archive=""
if test "${1:-}" = "--archive"; then
  archive="${2:-}"
  if test -z "$archive"; then
    echo "sync-vulndb: --archive requires a path" >&2
    exit 2
  fi
fi

cache_root="${XDG_CACHE_HOME:-$HOME/.cache}"
dest="${BITWING_VULNDB:-$cache_root/bitwing/vulndb}"
case "$dest" in
  ""|/|.|"$HOME"|"$HOME"/)
    echo "sync-vulndb: unsafe destination: $dest" >&2
    exit 2
    ;;
esac
govulncheck_bin="$(command -v govulncheck 2>/dev/null || true)"
if test -z "$govulncheck_bin" ||
  ! "$govulncheck_bin" -version 2>&1 | grep -Fq "Scanner: govulncheck@v1.4.0"; then
  go_bin="$(go env GOBIN)"
  if test -z "$go_bin"; then
    go_path="$(go env GOPATH)"
    go_bin="${go_path%%:*}/bin"
  fi
  if test -z "$go_bin" || test "$go_bin" = "/bin"; then
    echo "sync-vulndb: cannot resolve Go's install directory" >&2
    exit 1
  fi
  go install golang.org/x/vuln/cmd/govulncheck@v1.4.0
  govulncheck_bin="$go_bin/govulncheck"
fi
if ! test -x "$govulncheck_bin" ||
  ! "$govulncheck_bin" -version 2>&1 | grep -Fq "Scanner: govulncheck@v1.4.0"; then
  echo "sync-vulndb: govulncheck v1.4.0 is unavailable at $govulncheck_bin" >&2
  exit 1
fi
stage="$(mktemp -d "${TMPDIR:-/tmp}/bitwing-vulndb.XXXXXX")"

cleanup() {
  rm -rf "$stage"
}
trap cleanup EXIT

if test -z "$archive"; then
  archive="$stage/vulndb.zip"
  curl -fsSL https://vuln.go.dev/vulndb.zip -o "$archive"
fi

mkdir -p "$stage/db"
unzip -q "$archive" -d "$stage/db"
test -f "$stage/db/index/db.json"
test -f "$stage/db/index/modules.json"

mkdir -p "$(dirname "$dest")"
previous="$dest.previous"
if ! test -e "$dest" && test -e "$previous"; then
  mv "$previous" "$dest"
fi
rm -rf "$previous"
if test -e "$dest"; then
  mv "$dest" "$previous"
fi
if ! mv "$stage/db" "$dest"; then
  rm -rf "$dest"
  if test -e "$previous"; then
    mv "$previous" "$dest"
  fi
  exit 1
fi
rm -rf "$previous"
echo "Go vulnerability database current at $dest"

#!/usr/bin/env bash
# Fail when bitwing's covered surface (the bitwingconfig.Config shape or any
# command path) changes without the
# snapshot regenerated and the change recorded in CHANGELOG.md. A structural
# break additionally requires a `(Breaking)` marker in [Unreleased] and a
# docs/migrations section. See VERSIONING.md; bin/gen-surface.sh regenerates.

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

SNAP=.apisnapshot
FILES=(config.txt cli.txt)

if command -v go >/dev/null 2>&1 && [[ -d backend/cmd/surface && -d backend/cmd/bitwing ]]; then
  if [[ ! -d "$SNAP" ]]; then
    echo "check-surface: $SNAP/ is missing; run bash bin/gen-surface.sh and commit it" >&2
    exit 1
  fi
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  go -C "$ROOT/backend" run ./cmd/surface "$tmp" >/dev/null
  # Command paths come from the binary, the only thing that knows what it
  # dispatches however a command is wired.
  go -C "$ROOT/backend" run ./cmd/bitwing tools surface -o plain >"$tmp/cli.txt"
  if ! diff -rq "$SNAP" "$tmp" >/dev/null 2>&1; then
    echo "check-surface: the surface changed but $SNAP/ is stale." >&2
    echo "" >&2
    diff -ru "$SNAP" "$tmp" >&2 || true
    echo "" >&2
    echo "Regenerate and commit it:  bash bin/gen-surface.sh && git add $SNAP" >&2
    exit 1
  fi
fi

base="${BASE_REF:-}"
if [[ -z "$base" ]]; then
  if git rev-parse --verify --quiet origin/main >/dev/null; then
    base="origin/main"
  elif git rev-parse --verify --quiet main >/dev/null; then
    base="main"
  elif git rev-parse --verify --quiet HEAD~1 >/dev/null; then
    base="HEAD~1"
  else
    echo "check-surface: no comparison base; skipping range classification" >&2
    exit 0
  fi
fi

work=$(mktemp -d)
old=$(mktemp -d)
trap 'rm -rf "${tmp:-}" "$work" "$old"' EXIT

# keytype normalizes a snapshot into sorted "key<TAB>type" lines. C locale keeps
# the collation matching the generator's byte-order sort so join/comm line up.
keytype() {
  LC_ALL=C awk '
    substr($0,1,1)=="#" || !NF { next }
    { p=index($0,": ");
      if (p>0) print substr($0,1,p-1) "\t" substr($0,p+2);
      else     print $0 "\t" }
  ' "$1" | LC_ALL=C sort
}

surface_changed=false
breaks=""
for f in "${FILES[@]}"; do
  if [[ -f "$SNAP/$f" ]]; then
    cp "$SNAP/$f" "$work/$f"
  else
    : >"$work/$f"
  fi
  git show "$base:$SNAP/$f" >"$old/$f" 2>/dev/null || : >"$old/$f"

  if ! diff -q "$old/$f" "$work/$f" >/dev/null 2>&1; then
    surface_changed=true
  fi

  # Additions are non-breaking. Computed over files rather than a two-file awk,
  # so an empty base snapshot can't be misread as the new one.
  keytype "$old/$f" >"$old/$f.kt"
  keytype "$work/$f" >"$work/$f.kt"
  LC_ALL=C cut -f1 "$old/$f.kt" >"$old/$f.k"
  LC_ALL=C cut -f1 "$work/$f.kt" >"$work/$f.k"

  file_breaks=""
  while IFS= read -r k; do
    [[ -n "$k" ]] && file_breaks+="  removed:      $k"$'\n'
  done < <(LC_ALL=C comm -23 "$old/$f.k" "$work/$f.k")
  while IFS=$'\t' read -r k ov nv; do
    [[ -n "$k" && "$ov" != "$nv" ]] && file_breaks+="  type-changed: $k ($ov -> $nv)"$'\n'
  done < <(LC_ALL=C join -t$'\t' "$old/$f.kt" "$work/$f.kt")

  if [[ -n "$file_breaks" ]]; then
    breaks+="$f:"$'\n'"$file_breaks"
  fi
done

if [[ "$surface_changed" != "true" ]]; then
  exit 0
fi

unreleased_bullets() {
  awk '
    function flush() {
      if (bullet != "") print bullet
      bullet = ""
    }
    /^## / {
      if (inrel) exit
      inrel = tolower($0) == "## [unreleased]"
      next
    }
    inrel && /^- / { flush(); bullet = $0; next }
    inrel && bullet != "" && /^[[:blank:]]+[^[:space:]]/ {
      sub(/^[[:blank:]]+/, "")
      bullet = bullet " " $0
      next
    }
    inrel { flush() }
    END { flush() }
  ' | LC_ALL=C sort -u
}
new_bullets=$(LC_ALL=C comm -13 \
  <(git show "$base:CHANGELOG.md" 2>/dev/null | unreleased_bullets) \
  <(unreleased_bullets < CHANGELOG.md))

if [[ -z "$new_bullets" ]]; then
  echo "check-surface: the covered surface changed without a CHANGELOG entry." >&2
  echo "" >&2
  echo "Add a bullet under ## [Unreleased] in CHANGELOG.md describing the change." >&2
  exit 1
fi

if [[ -n "$breaks" ]]; then
  # Only a list item counts as the marker; prose merely mentioning "(Breaking)"
  # must not satisfy the gate.
  has_breaking=false
  # Process substitution rather than a pipe: with pipefail, grep -q closing a
  # large changelog at its first match makes printf report EPIPE and turns a
  # real marker into a false negative.
  if grep -qF '(Breaking)' < <(printf '%s\n' "$new_bullets"); then
    has_breaking=true
  fi
  has_migration=false
  for m in docs/migrations/*.md; do
    if [[ -f "$m" && ${m##*/} != "README.md" ]] &&
      awk -v link="($m" '
        index($0, "(Breaking)") && (index($0, link ")") || index($0, link "#")) { found = 1 }
        END { exit !found }
      ' <<< "$new_bullets"; then
      has_migration=true
    fi
  done
  if [[ "$has_breaking" != "true" || "$has_migration" != "true" ]]; then
    echo "check-surface: STRUCTURAL breaking change to the covered surface:" >&2
    echo "" >&2
    printf '%s' "$breaks" >&2
    echo "" >&2
    [[ "$has_breaking" != "true" ]] && echo "  - add a '(Breaking)' marker to the CHANGELOG [Unreleased] entry" >&2
    [[ "$has_migration" != "true" ]] && echo "  - link a docs/migrations/<surface>.md guide from the breaking entry" >&2
    echo "" >&2
    echo "See VERSIONING.md. If this was not meant to break, restore the field/command." >&2
    exit 1
  fi
fi

exit 0

#!/usr/bin/env bash
# Fail when a commit touches a covered stability surface without adding an entry
# under CHANGELOG.md's [Unreleased] section. See VERSIONING.md for the policy.
# BASE_REF overrides the comparison base.

set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

base="${BASE_REF:-}"
if [[ -z "$base" ]]; then
  if git rev-parse --verify --quiet origin/main >/dev/null; then
    base="origin/main"
  elif git rev-parse --verify --quiet main >/dev/null; then
    base="main"
  elif git rev-parse --verify --quiet HEAD~1 >/dev/null; then
    base="HEAD~1"
  else
    echo "check-changelog: no comparison base; skipping"
    exit 0
  fi
fi

# Untracked files are unioned in because a whole new covered file is invisible
# to every git diff until it is added.
changed=()
while IFS= read -r file; do
  changed+=("$file")
done < <(
  {
    git diff --name-only "$base"...HEAD
    git diff --name-only HEAD
    git diff --name-only --cached
    git ls-files --others --exclude-standard
  } | sort -u
)

is_covered() {
  case "$1" in
    *_test.go)                       return 1 ;;
    backend/cmd/bitwing/*)           return 0 ;;
    backend/internal/bitwingconfig/*) return 0 ;;
    backend/internal/config/*)       return 0 ;;
    backend/internal/app/*)          return 0 ;;
    .sparkwing/jobs/install.go|bin/install-bitwing.sh) return 0 ;;
  esac
  return 1
}

covered_changes=()
changelog_touched=false
for f in "${changed[@]}"; do
  [[ -z "$f" ]] && continue
  if [[ "$f" == "CHANGELOG.md" ]]; then
    changelog_touched=true
    continue
  fi
  if is_covered "$f"; then
    covered_changes+=("$f")
  fi
done

if [[ ${#covered_changes[@]} -eq 0 ]]; then
  exit 0
fi

if [[ "$changelog_touched" == "true" ]]; then
  unreleased_bullets() {
    awk '
      /^## / { if (inrel) exit; inrel = tolower($0) == "## [unreleased]"; next }
      inrel && /^- / { print }
    ' | LC_ALL=C sort -u
  }
  added=$(LC_ALL=C comm -13 \
    <(git show "$base:CHANGELOG.md" 2>/dev/null | unreleased_bullets) \
    <(unreleased_bullets < CHANGELOG.md))
  if [[ -n "$added" ]]; then
    exit 0
  fi
fi

echo "check-changelog: CHANGELOG.md [Unreleased] entry required" >&2
echo "" >&2
echo "Covered surfaces changed (see VERSIONING.md):" >&2
for f in "${covered_changes[@]}"; do
  echo "  $f" >&2
done
echo "" >&2
echo "Add an entry under ## [Unreleased] in CHANGELOG.md, then re-run." >&2
exit 1

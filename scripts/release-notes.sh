#!/usr/bin/env bash
# Prints the notes for a release: the version's section in CHANGELOG.md.
# Fails when the tag is not a version like v0.1.0 or has no section, so the
# release workflow runs it before it builds anything. Run it before tagging:
#
#   scripts/release-notes.sh v0.1.0
set -euo pipefail

tag="${1:-}"
if ! [[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "usage: $0 vX.Y.Z (got \"$tag\")" >&2
  exit 2
fi

cd "$(dirname "$0")/.."
notes="$(awk -v head="## ${tag#v}" '
  $0 == head || index($0, head " ") == 1 { on = 1; next }
  /^## / { on = 0 }
  on
' CHANGELOG.md)"
if [ -z "${notes//[[:space:]]/}" ]; then
  echo "CHANGELOG.md has no \"## ${tag#v}\" section." >&2
  exit 1
fi
echo "$notes"

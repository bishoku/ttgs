#!/bin/sh
# Attach the verified bundle to the current branch when the main checkout's .git is writable.
# Only indexes files identical to the delivered tree, after validating a temporary index.
set -eu
root=$(git rev-parse --show-toplevel)
cd "$root"
bundle=${1:-ttgs-phases.bundle}
git bundle verify "$bundle"
branch=$(git symbolic-ref -q HEAD) || { echo "A checked-out branch is required" >&2; exit 1; }
old=$(git rev-parse HEAD)
git diff --cached --quiet || { echo "Existing staged changes; import stopped" >&2; exit 1; }
git fetch --no-tags "$bundle" refs/heads/main
new=$(git rev-parse FETCH_HEAD)
git merge-base --is-ancestor "$old" "$new" || { echo "Branches have diverged" >&2; exit 1; }
expected=$(git rev-parse "$new^{tree}")
tmp=$(mktemp -d)
trap 'rm -f "$tmp/index" "$tmp/paths"; rmdir "$tmp"' EXIT
git ls-tree -rz --name-only "$new" > "$tmp/paths"
GIT_INDEX_FILE="$tmp/index" git read-tree "$old"
GIT_INDEX_FILE="$tmp/index" git --literal-pathspecs add --pathspec-from-file="$tmp/paths" --pathspec-file-nul
[ "$(GIT_INDEX_FILE="$tmp/index" git write-tree)" = "$expected" ] || { echo "Working files differ from delivered tree" >&2; exit 1; }
git --literal-pathspecs add --pathspec-from-file="$tmp/paths" --pathspec-file-nul
[ "$(git write-tree)" = "$expected" ] || { echo "Index changed concurrently" >&2; exit 1; }
git update-ref -m 'Import verified TTGS phase commits' "$branch" "$new" "$old"
git status --short --branch

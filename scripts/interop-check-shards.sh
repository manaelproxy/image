#!/usr/bin/env bash
# Checks that the shards of the Interop workflow ran every top-level test
# of internal/interop exactly once, from the lists of the test names that
# each shard ran, one file per shard named after it, such as av1-a.txt.
# It fails when a test ran in no shard, for instance because a shard
# stopped early, in more than one, or ran without go test -list listing
# it, and prints a GitHub Actions error line for each.
#
# Usage: scripts/interop-check-shards.sh <directory> <av1> <stress>
#
# <av1> is true when the AV1 shards ran, and anything else when they were
# skipped; the AV1 tests, which they alone run, are then left out.
# <stress> is true when the shards of the stress streams of the AV1 High
# and Professional profiles ran, and anything else when they were
# skipped, as a pull request skips them; their tests are then left out.
#
# go test -list prints the package's tests, benchmarks, fuzz targets and
# examples, then a line "ok <package> <time>". Benchmarks run with -bench
# in a single shard and are left out. The stress shards, whose names
# start with stress-, such as stress-1.txt and stress-high-1.txt, share
# one test for each profile, which counts once.

set -euo pipefail

if [ $# -ne 3 ]; then
  echo "usage: $0 <directory> <av1> <stress>" >&2
  exit 2
fi
shards=$(cd "$1" && pwd)
av1=$2
stress=$3

cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

go test -tags interop -list . ./internal/interop/ |
  grep -E '^(Test|Fuzz|Example)' |
  if [ "$av1" = true ]; then cat; else grep -v '^TestAV1'; fi |
  if [ "$stress" = true ]; then cat; else grep -Ev '^TestAV1DecodeArgonStress(High|Professional)$'; fi |
  sort > "$tmp/all.txt"
{
  find "$shards" -name '*.txt' ! -name 'stress-*' -exec cat {} +
  find "$shards" -name 'stress-*.txt' -exec cat {} + | sort -u
} | sort > "$tmp/ran.txt"

echo "$(wc -l < "$tmp/all.txt") tests in the package, $(wc -l < "$tmp/ran.txt") run:"
wc -l "$shards"/*.txt
status=0
for name in $(comm -23 "$tmp/all.txt" <(uniq "$tmp/ran.txt")); do
  echo "::error::$name ran in no shard"
  status=1
done
for name in $(uniq -d "$tmp/ran.txt"); do
  echo "::error::$name ran in more than one shard: $(grep -lx "$name" "$shards"/*.txt | xargs -n1 basename | tr '\n' ' ')"
  status=1
done
for name in $(comm -13 "$tmp/all.txt" <(uniq "$tmp/ran.txt")); do
  echo "::error::$name ran but is not listed by go test -list"
  status=1
done
exit "$status"

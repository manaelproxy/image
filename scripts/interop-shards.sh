#!/bin/sh
# Decides which shards of the Interop workflow a change can affect, from
# the paths it changes, one per line on standard input. It prints two
# lines for GITHUB_OUTPUT: run=true when any path is other than Markdown,
# and av1=true when any path is one the AV1 tests depend on.
#
# Usage: git diff --name-only origin/main... | scripts/interop-shards.sh
#
# The AV1 tests depend on internal/av1, internal/heif, internal/ycbcr and
# internal/imagetest, on the files of internal/interop other than those
# of the other formats' tests, and on the scripts that install the
# reference codecs and the Argon streams, the module files, the workflow
# and the script that checks its shards. A new file in internal/interop
# counts as theirs until it is named below with the other formats' tests.

set -eu

run=false
av1=false
while IFS= read -r file; do
  case $file in
  '' | *.md) continue ;;
  esac
  run=true
  case $file in
  internal/av1/* | internal/heif/* | internal/ycbcr/* | internal/imagetest/* | \
    scripts/install-argon-streams.sh | scripts/argon-streams.txt | \
    scripts/install-reference-codecs.sh | scripts/interop-check-shards.sh | \
    go.mod | go.sum | .github/workflows/interop.yml)
    av1=true
    ;;
  internal/interop/*)
    case ${file#internal/interop/} in
    alph* | anim* | apng* | avif* | bench* | brotli* | gainmap* | hdrpng* | \
      heif* | jpegdata* | jpegxl* | jxl* | ultrahdr* | vp8* | webp*) ;;
    *) av1=true ;;
    esac
    ;;
  esac
done

echo "run=$run"
echo "av1=$av1"

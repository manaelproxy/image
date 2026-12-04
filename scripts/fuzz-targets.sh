#!/usr/bin/env bash
# Lists every fuzz target of the module, for the matrix of the Fuzz
# workflow. It prints one line of JSON, an array of objects that each
# give a target's package and name:
#
#   [{"package":"manael.org/x/image/webp","name":"FuzzDecode"},...]
#
# Usage: scripts/fuzz-targets.sh
#
# Targets are found by name, so a new Fuzz function joins without being
# listed anywhere. go test -list prints the matching names of a package's
# tests and then a line "ok <package> <time>", so each name is paired
# with the package line that follows it.

set -euo pipefail

cd "$(dirname "$0")/.."

go test -list '^Fuzz' ./... | awk '
  /^Fuzz/ { names[n++] = $1; next }
  /^ok/ { for (i = 0; i < n; i++) printf "{\"package\":\"%s\",\"name\":\"%s\"}\n", $2, names[i]; n = 0 }
' | jq -sc .

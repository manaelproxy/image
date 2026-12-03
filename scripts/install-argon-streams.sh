#!/bin/sh
# Installs the AV1 Main profile streams of the Argon conformance suite,
# AOMedia's conformance streams for AV1, with their reference MD5s, for
# the interoperability tests in internal/interop: the streams/*.obu and
# md5_ref/*.md5 files of the profile0_core, profile0_core_special,
# profile0_not_annexb, profile0_not_annexb_special and profile0_stress
# sets, and the streams/*.obu files of the profile0_error set, which
# have no reference MD5.
#
# Usage: scripts/install-argon-streams.sh [DIR]
#
# The files are installed into DIR, by default .tools/share/argon in the
# repository root, where the tests look for them next to the reference
# codecs; ARGON points the tests at another copy.
#
# The suite is published only as one ZIP archive of 7 GB, of which these
# files take about 1.4 GB. scripts/argon-streams.txt lists each file with
# its SHA-256, the offset of its local file header in the archive, and
# the number of bytes up to the next member, so each is read on its own
# with an HTTP range request and unpacked by funzip, which comes with
# unzip. Requests carry the ETag of the pinned archive in If-Match, so a
# changed archive fails rather than give other bytes, and each file is
# checked against its SHA-256 before it is installed. Files already
# installed with the listed hash are kept.
#
# For a new version of the suite, download the archive once and list its
# members with zipinfo -v, which prints the offset of each local header;
# update the constants below, the list, and argonVersion in
# internal/interop/av1_test.go.

set -eu

ARGON_VERSION=2.1.1
ARGON_URL=https://aom-cwg-av1-argon-streams-public.s3.us-east-1.amazonaws.com/argon_coveragetool_av1_base_and_extended_profiles_v2.1.1.zip
ARGON_ETAG='"6c00e64ca1159188b1b5312c2b65156b-410"'

root=$(cd "$(dirname "$0")/.." && pwd)
dest=${1:-"$root/.tools/share/argon"}
mkdir -p "$dest"
dest=$(cd "$dest" && pwd)

for tool in curl funzip sha256sum; do
	if ! command -v "$tool" >/dev/null; then
		echo "$tool is needed to install the Argon streams; install it first." >&2
		exit 1
	fi
done

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The files not yet installed with their listed hash. The hashes are
# compared as strings rather than with sha256sum --check, whose output for
# a missing file differs between implementations.
while read -r sum offset length name; do
	have=$(sha256sum "$dest/$name" 2>/dev/null | cut -d " " -f 1)
	if [ "$have" != "$sum" ]; then
		echo "$sum $offset $length $name"
	fi
done <"$root/scripts/argon-streams.txt" >"$work/todo"
total=$(wc -l <"$root/scripts/argon-streams.txt")
missing=$(wc -l <"$work/todo")

if [ "$missing" -gt 0 ]; then
	if ! curl --fail --silent --show-error --range 0-0 --header "If-Match: $ARGON_ETAG" \
		--output /dev/null "$ARGON_URL"; then
		echo "$ARGON_URL is not the pinned archive with ETag $ARGON_ETAG." >&2
		exit 1
	fi
	export ARGON_URL ARGON_ETAG dest
	# Eight files at a time. A file that fails its check stops xargs.
	xargs -n 4 -P 8 sh -c '
		file=$dest/$4
		mkdir -p "${file%/*}"
		curl --fail --silent --show-error --retry 3 --header "If-Match: $ARGON_ETAG" \
			--range "$2-$(($2 + $3 - 1))" "$ARGON_URL" | funzip >"$file.part"
		have=$(sha256sum "$file.part" | cut -d " " -f 1)
		if [ "$have" != "$1" ]; then
			rm -f "$file.part"
			echo "$4 has SHA-256 $have, want $1." >&2
			exit 255
		fi
		mv "$file.part" "$file"
	' sh <"$work/todo"
fi
echo "$ARGON_VERSION" >"$dest/VERSION"
echo "Installed the $total files of the Argon conformance suite $ARGON_VERSION into $dest ($missing downloaded)"

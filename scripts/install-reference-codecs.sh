#!/bin/sh
# Installs the pinned reference codecs for the interoperability tests in
# internal/interop: cwebp, dwebp, img2webp, webpmux and anim_dump from
# libwebp, and avifenc and avifdec from libavif. Each archive is checked
# against its SHA-256 before it is unpacked. The tools are for development
# and CI only; the module never runs them outside the interop build tag.
#
# Usage: scripts/install-reference-codecs.sh [DIR]
#
# The executables are installed into DIR/bin, by default .tools/bin in the
# repository root. Prebuilt releases exist for Linux on x86-64 (both
# libraries) and arm64 (libwebp only); elsewhere, build the pinned versions
# yourself and point CWEBP, DWEBP, IMG2WEBP, WEBPMUX, ANIM_DUMP, AVIFENC and
# AVIFDEC at them.
#
# When updating a version, update its checksums here and the matching
# constant in internal/interop/tools_test.go.

set -eu

LIBWEBP_VERSION=1.6.0
LIBWEBP_SHA256_LINUX_X86_64=1c5ffab71efecefa0e3c23516c3a3a1dccb45cc310ae1095c6f14ae268e38067
LIBWEBP_SHA256_LINUX_AARCH64=69f5eebe203e0f3942fe37986209a1725741be19c152950a4283b376c95ec798

LIBAVIF_VERSION=1.4.2
LIBAVIF_SHA256_LINUX_X86_64=faf58a670ffbfdc0e3559e6d37592cff277c447dd39453f1cd1d7d7f5a20b8ef

root=$(cd "$(dirname "$0")/.." && pwd)
dest=${1:-"$root/.tools"}
mkdir -p "$dest/bin"
dest=$(cd "$dest" && pwd)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# fetch URL SHA256 FILE downloads URL to FILE and verifies it.
fetch() {
	curl --fail --silent --show-error --location --retry 3 --output "$3" "$1"
	echo "$2  $3" | sha256sum --check --quiet -
}

os=$(uname -s)
arch=$(uname -m)
if [ "$os" != Linux ]; then
	echo "No pinned prebuilt reference codecs for $os; build libwebp $LIBWEBP_VERSION and libavif $LIBAVIF_VERSION and set CWEBP, DWEBP, IMG2WEBP, WEBPMUX, ANIM_DUMP, AVIFENC and AVIFDEC." >&2
	exit 1
fi

case "$arch" in
x86_64)
	webp_platform=linux-x86-64
	webp_sha256=$LIBWEBP_SHA256_LINUX_X86_64
	;;
aarch64 | arm64)
	webp_platform=linux-aarch64
	webp_sha256=$LIBWEBP_SHA256_LINUX_AARCH64
	;;
*)
	echo "No pinned prebuilt libwebp for $arch." >&2
	exit 1
	;;
esac

webp=libwebp-$LIBWEBP_VERSION-$webp_platform
fetch "https://storage.googleapis.com/downloads.webmproject.org/releases/webp/$webp.tar.gz" \
	"$webp_sha256" "$work/libwebp.tar.gz"
tar -xzf "$work/libwebp.tar.gz" -C "$work"
for tool in cwebp dwebp img2webp webpmux anim_dump; do
	install -m 0755 "$work/$webp/bin/$tool" "$dest/bin/"
done
echo "Installed cwebp, dwebp, img2webp, webpmux and anim_dump $LIBWEBP_VERSION into $dest/bin"

if [ "$arch" = x86_64 ]; then
	fetch "https://github.com/AOMediaCodec/libavif/releases/download/v$LIBAVIF_VERSION/linux-artifacts.zip" \
		"$LIBAVIF_SHA256_LINUX_X86_64" "$work/libavif.zip"
	mkdir "$work/libavif"
	unzip -q "$work/libavif.zip" -d "$work/libavif"
	install -m 0755 "$work/libavif/avifenc" "$work/libavif/avifdec" "$dest/bin/"
	echo "Installed avifenc and avifdec $LIBAVIF_VERSION into $dest/bin"
else
	echo "No pinned prebuilt libavif for $arch; build libavif $LIBAVIF_VERSION and set AVIFENC and AVIFDEC." >&2
fi

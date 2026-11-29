#!/bin/sh
# Installs the pinned reference codecs for the interoperability tests in
# internal/interop: cwebp, dwebp, img2webp, webpmux and anim_dump from
# libwebp, avifenc and avifdec from libavif, and ultrahdr_app from
# libultrahdr. Each archive is checked against its SHA-256 before it is
# unpacked. The tools are for development and CI only; the module never
# runs them outside the interop build tag.
#
# Usage: scripts/install-reference-codecs.sh [DIR]
#
# The executables are installed into DIR/bin, by default .tools/bin in the
# repository root. Prebuilt releases exist for Linux on x86-64 (libwebp and
# libavif) and arm64 (libwebp only); elsewhere, build the pinned versions
# yourself and point CWEBP, DWEBP, IMG2WEBP, WEBPMUX, ANIM_DUMP, AVIFENC and
# AVIFDEC at them. libultrahdr publishes no prebuilt tools, so ultrahdr_app
# is built here from the pinned source releases of libultrahdr and of the
# libjpeg-turbo it links, which needs CMake and a C and C++ compiler;
# ULTRAHDR_APP points the tests at another build.
#
# When updating a version, update its checksums here and the matching
# constant in internal/interop/tools_test.go.

set -eu

LIBWEBP_VERSION=1.6.0
LIBWEBP_SHA256_LINUX_X86_64=1c5ffab71efecefa0e3c23516c3a3a1dccb45cc310ae1095c6f14ae268e38067
LIBWEBP_SHA256_LINUX_AARCH64=69f5eebe203e0f3942fe37986209a1725741be19c152950a4283b376c95ec798

LIBAVIF_VERSION=1.4.2
LIBAVIF_SHA256_LINUX_X86_64=faf58a670ffbfdc0e3559e6d37592cff277c447dd39453f1cd1d7d7f5a20b8ef

LIBULTRAHDR_VERSION=2.0.2
LIBULTRAHDR_SHA256=aa8d193bb887c348c419780511dd03b374f4e07af8812b6d3f80c8537cf1ef2c
LIBJPEG_TURBO_VERSION=3.1.2
LIBJPEG_TURBO_SHA256=8f0012234b464ce50890c490f18194f913a7b1f4e6a03d6644179fa0f867d0cf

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

# ultrahdr_app, built statically against libjpeg-turbo, without SIMD so
# that no assembler is needed (libjpeg-turbo's SIMD code computes the same
# results as its C code), and without the optional HEIF support.
fetch "https://github.com/libjpeg-turbo/libjpeg-turbo/releases/download/$LIBJPEG_TURBO_VERSION/libjpeg-turbo-$LIBJPEG_TURBO_VERSION.tar.gz" \
	"$LIBJPEG_TURBO_SHA256" "$work/libjpeg-turbo.tar.gz"
fetch "https://github.com/google/libultrahdr/archive/refs/tags/v$LIBULTRAHDR_VERSION.tar.gz" \
	"$LIBULTRAHDR_SHA256" "$work/libultrahdr.tar.gz"
tar -xzf "$work/libjpeg-turbo.tar.gz" -C "$work"
tar -xzf "$work/libultrahdr.tar.gz" -C "$work"
jobs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 2)
cmake -S "$work/libjpeg-turbo-$LIBJPEG_TURBO_VERSION" -B "$work/jpeg-build" \
	-DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$work/jpeg" -DCMAKE_INSTALL_LIBDIR=lib \
	-DENABLE_SHARED=OFF -DENABLE_STATIC=ON -DWITH_SIMD=OFF -DWITH_TURBOJPEG=OFF \
	-DCMAKE_POSITION_INDEPENDENT_CODE=ON >/dev/null
cmake --build "$work/jpeg-build" --parallel "$jobs" >/dev/null
cmake --install "$work/jpeg-build" >/dev/null
cmake -S "$work/libultrahdr-$LIBULTRAHDR_VERSION" -B "$work/uhdr-build" \
	-DCMAKE_BUILD_TYPE=Release -DCMAKE_PREFIX_PATH="$work/jpeg" \
	-DBUILD_SHARED_LIBS=OFF -DUHDR_BUILD_EXAMPLES=ON -DUHDR_BUILD_DEPS=OFF \
	-DUHDR_ENABLE_HEIF=OFF -DUHDR_ENABLE_INSTALL=OFF >/dev/null
cmake --build "$work/uhdr-build" --parallel "$jobs" --target ultrahdr_app >/dev/null
install -m 0755 "$work/uhdr-build/ultrahdr_app" "$dest/bin/"
echo "Installed ultrahdr_app $LIBULTRAHDR_VERSION (libjpeg-turbo $LIBJPEG_TURBO_VERSION) into $dest/bin"

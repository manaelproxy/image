#!/bin/sh
# Installs the pinned reference codecs for the interoperability tests in
# internal/interop: cwebp, dwebp, img2webp, webpmux and anim_dump from
# libwebp, avifenc, avifdec and avifgainmaputil from libavif, cjxl, djxl
# and jxlinfo from libjxl, ultrahdr_app from libultrahdr, and ffmpeg from
# FFmpeg, and the files of the libjxl conformance suite, with the
# reference images of its test cases of layers, and of the Argon
# conformance suite for AV1. Each archive is checked against its SHA-256 before it is
# unpacked, and each Argon file and reference image after it is downloaded. The tools are for development and CI
# only; the module never runs them outside the interop build tag.
#
# Usage: scripts/install-reference-codecs.sh [DIR]
#
# The executables are installed into DIR/bin, by default .tools/bin in the
# repository root. Prebuilt releases exist for Linux on x86-64 (libwebp,
# libavif and libjxl) and arm64 (libwebp and libjxl); elsewhere, build the
# pinned versions yourself and point CWEBP, DWEBP, IMG2WEBP, WEBPMUX,
# ANIM_DUMP, AVIFENC, AVIFDEC, AVIFGAINMAPUTIL, CJXL, DJXL and JXLINFO at
# them. libjxl's archives are compressed with lzip, which must be
# installed. The conformance files are unpacked into DIR/share/jxl-conformance, where the
# tests look for them next to jxlinfo; JXL_CONFORMANCE points the tests at
# another copy. libultrahdr publishes no prebuilt tools, so ultrahdr_app
# is built here from the pinned source releases of libultrahdr and of the
# libjpeg-turbo it links, which needs CMake and a C and C++ compiler;
# ULTRAHDR_APP points the tests at another build. FFmpeg publishes source
# releases only too, so ffmpeg is built here, with nothing but its PNG and
# APNG codecs and the zlib they need, from the pinned source releases of
# FFmpeg and zlib, which needs a C compiler and make; FFMPEG points the
# tests at another build. The AV1 Main, High and Professional profile
# streams of the Argon conformance suite are installed by
# scripts/install-argon-streams.sh into DIR/share/argon, where the tests
# look for them next to avifdec; ARGON points the tests at another copy,
# and SKIP_ARGON=1 leaves them out.
#
# When updating a version, update its checksums here and the matching
# constant in internal/interop/tools_test.go.

set -eu

LIBWEBP_VERSION=1.6.0
LIBWEBP_SHA256_LINUX_X86_64=1c5ffab71efecefa0e3c23516c3a3a1dccb45cc310ae1095c6f14ae268e38067
LIBWEBP_SHA256_LINUX_AARCH64=69f5eebe203e0f3942fe37986209a1725741be19c152950a4283b376c95ec798

LIBAVIF_VERSION=1.4.2
LIBAVIF_SHA256_LINUX_X86_64=faf58a670ffbfdc0e3559e6d37592cff277c447dd39453f1cd1d7d7f5a20b8ef

LIBJXL_VERSION=0.13.0
LIBJXL_SHA256_LINUX_X86_64=637599dae477dbb4e6d6ee71b0554e8a65c20dc25fd2892cf2bebb935d54d527
LIBJXL_SHA256_LINUX_AARCH64=387ccda06301ebda7128c33dc2cce39962cf978eca5ddb6fb288775fc53ee2fc
# The conformance suite has no releases; it is pinned by commit, and the
# archive GitHub makes of that commit by its SHA-256.
JXL_CONFORMANCE_COMMIT=b1d0f990b03e57bf6d137c365cd5dc8b470b9191
JXL_CONFORMANCE_SHA256=5d006fb1e709e9736499b945044f41a2b9e4d9d9c403469fa849138e9559bef0
JXL_REFERENCE_BLENDMODES=6ef265631818f313a70cb23788d1185408ce07243db8d5940553e7ea7467b786
JXL_REFERENCE_SUNSET_LOGO=bf1c1d5626ced3746df867cf3e3a25f3d17512c2e837b5e3a04743660e42ad81
JXL_REFERENCE_ANIMATION_ICOS4D=77a060cfa0d4df183255424e13e4f41a90b3edcea1248e3f22a3b7fcafe89e49
JXL_REFERENCE_ANIMATION_ICOS4D_5=ddf2d3c90f64e55a4701c86fe603846d1d515e147e83e1f9cb6ea925d6266cf9
JXL_REFERENCE_ANIMATION_NEWTONS_CRADLE=4309286cd22fa4008db3dcceee6a72a806c9291bd7e035cf555f3b470d0693d8
JXL_REFERENCE_ANIMATION_SPLINE=a571c5cbba58affeeb43c44c13f81e2b1962727eb9d4e017e4f25d95c7388f10
JXL_REFERENCE_SPOT=82de72e756db992792b8e3eb5eac5194ef83e9ab4dc03e846492fbedde7b58da
JXL_REFERENCE_PATCHES_LOSSLESS=806201a2c99d27a54c400134b3db7bfc57476f9bc0775e59eea802d28aba75de

LIBULTRAHDR_VERSION=2.0.2
LIBULTRAHDR_SHA256=aa8d193bb887c348c419780511dd03b374f4e07af8812b6d3f80c8537cf1ef2c
LIBJPEG_TURBO_VERSION=3.1.2
LIBJPEG_TURBO_SHA256=8f0012234b464ce50890c490f18194f913a7b1f4e6a03d6644179fa0f867d0cf

FFMPEG_VERSION=9.1
FFMPEG_SHA256=1a4d394ae63d190a526cd052eb4415c156b5c5e2df37efab41a7de0b8fde2433
ZLIB_VERSION=1.3.2
ZLIB_SHA256=bb329a0a2cd0274d05519d61c667c062e06990d72e125ee2dfa8de64f0119d16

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
if ! command -v lzip >/dev/null; then
	echo "lzip is needed to unpack libjxl's tools; install it first." >&2
	exit 1
fi
if [ "$os" != Linux ]; then
	echo "No pinned prebuilt reference codecs for $os; build libwebp $LIBWEBP_VERSION, libavif $LIBAVIF_VERSION and libjxl $LIBJXL_VERSION and set CWEBP, DWEBP, IMG2WEBP, WEBPMUX, ANIM_DUMP, AVIFENC, AVIFDEC, AVIFGAINMAPUTIL, CJXL, DJXL and JXLINFO." >&2
	exit 1
fi

case "$arch" in
x86_64)
	webp_platform=linux-x86-64
	webp_sha256=$LIBWEBP_SHA256_LINUX_X86_64
	jxl_platform=linux-x86_64
	jxl_sha256=$LIBJXL_SHA256_LINUX_X86_64
	;;
aarch64 | arm64)
	webp_platform=linux-aarch64
	webp_sha256=$LIBWEBP_SHA256_LINUX_AARCH64
	jxl_platform=linux-aarch64
	jxl_sha256=$LIBJXL_SHA256_LINUX_AARCH64
	;;
*)
	echo "No pinned prebuilt libwebp or libjxl for $arch." >&2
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
	install -m 0755 "$work/libavif/avifenc" "$work/libavif/avifdec" "$work/libavif/avifgainmaputil" "$dest/bin/"
	echo "Installed avifenc, avifdec and avifgainmaputil $LIBAVIF_VERSION into $dest/bin"
else
	echo "No pinned prebuilt libavif for $arch; build libavif $LIBAVIF_VERSION and set AVIFENC, AVIFDEC and AVIFGAINMAPUTIL." >&2
fi

# cjxl, djxl and jxlinfo, from libjxl's statically linked release, and the
# conformance suite's bitstreams and reference values.
fetch "https://github.com/libjxl/libjxl/releases/download/v$LIBJXL_VERSION/jxl-$jxl_platform-static.tar.lz" \
	"$jxl_sha256" "$work/libjxl.tar.lz"
mkdir "$work/libjxl"
lzip -d "$work/libjxl.tar.lz"
tar -xf "$work/libjxl.tar" -C "$work/libjxl"
install -m 0755 "$work/libjxl/tools/cjxl" "$work/libjxl/tools/djxl" "$work/libjxl/tools/jxlinfo" "$dest/bin/"
echo "Installed cjxl, djxl and jxlinfo $LIBJXL_VERSION into $dest/bin"
fetch "https://github.com/libjxl/conformance/archive/$JXL_CONFORMANCE_COMMIT.tar.gz" \
	"$JXL_CONFORMANCE_SHA256" "$work/jxl-conformance.tar.gz"
rm -rf "$dest/share/jxl-conformance"
mkdir -p "$dest/share/jxl-conformance"
tar -xzf "$work/jxl-conformance.tar.gz" -C "$dest/share/jxl-conformance" --strip-components 1
echo "$JXL_CONFORMANCE_COMMIT" >"$dest/share/jxl-conformance/COMMIT"
# The reference image of a test case, reference_image.npy, is not in the
# archive but in the suite's bucket, named by the SHA-256 that the
# test.json of the case gives at the pinned commit. The tests compare the
# images that they composite of layers, and the frames of animations,
# with theirs; ref.png is a preview that differs from them. blendmodes and
# blendmodes_5 share theirs, and so do animation_spline and
# animation_spline_5.
for ref in \
	blendmodes:$JXL_REFERENCE_BLENDMODES \
	blendmodes_5:$JXL_REFERENCE_BLENDMODES \
	sunset_logo:$JXL_REFERENCE_SUNSET_LOGO \
	animation_icos4d:$JXL_REFERENCE_ANIMATION_ICOS4D \
	animation_icos4d_5:$JXL_REFERENCE_ANIMATION_ICOS4D_5 \
	animation_newtons_cradle:$JXL_REFERENCE_ANIMATION_NEWTONS_CRADLE \
	animation_spline:$JXL_REFERENCE_ANIMATION_SPLINE \
	animation_spline_5:$JXL_REFERENCE_ANIMATION_SPLINE \
	spot:$JXL_REFERENCE_SPOT \
	patches_lossless:$JXL_REFERENCE_PATCHES_LOSSLESS; do
	fetch "https://storage.googleapis.com/jxl-conformance/objects/${ref#*:}" "${ref#*:}" \
		"$dest/share/jxl-conformance/testcases/${ref%%:*}/reference_image.npy"
done
echo "Installed the libjxl conformance suite at $JXL_CONFORMANCE_COMMIT into $dest/share/jxl-conformance"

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

# ffmpeg, with only the APNG demuxer and muxer, the PNG and APNG decoders
# and encoders, the image2 and rawvideo formats the tests read and write
# frames with, and file input and output. It is built against a static
# zlib and without assembly, so that neither the system's libraries nor an
# assembler is needed, and nothing is detected from the system.
fetch "https://github.com/madler/zlib/releases/download/v$ZLIB_VERSION/zlib-$ZLIB_VERSION.tar.gz" \
	"$ZLIB_SHA256" "$work/zlib.tar.gz"
fetch "https://ffmpeg.org/releases/ffmpeg-$FFMPEG_VERSION.tar.xz" \
	"$FFMPEG_SHA256" "$work/ffmpeg.tar.xz"
tar -xzf "$work/zlib.tar.gz" -C "$work"
tar -xJf "$work/ffmpeg.tar.xz" -C "$work"
(cd "$work/zlib-$ZLIB_VERSION" && ./configure --static --prefix="$work/zlib" >/dev/null &&
	make -j"$jobs" >/dev/null && make install >/dev/null)
mkdir "$work/ffmpeg-build"
(cd "$work/ffmpeg-build" && "$work/ffmpeg-$FFMPEG_VERSION/configure" \
	--disable-everything --disable-autodetect --disable-asm --disable-doc \
	--disable-network --disable-ffplay --disable-ffprobe --disable-debug \
	--enable-zlib --extra-cflags="-I$work/zlib/include" --extra-ldflags="-L$work/zlib/lib" \
	--enable-protocol=file --enable-demuxer=apng,image2,rawvideo \
	--enable-muxer=apng,image2,rawvideo --enable-decoder=apng,png,rawvideo \
	--enable-encoder=apng,png,rawvideo >/dev/null &&
	make -j"$jobs" ffmpeg >/dev/null)
install -m 0755 "$work/ffmpeg-build/ffmpeg" "$dest/bin/"
echo "Installed ffmpeg $FFMPEG_VERSION (zlib $ZLIB_VERSION) into $dest/bin"

# The AV1 Main, High and Professional profile streams of the Argon
# conformance suite and their reference MD5s.
if [ "${SKIP_ARGON:-}" = 1 ]; then
	echo "Skipped the Argon conformance suite (SKIP_ARGON=1)"
else
	"$root/scripts/install-argon-streams.sh" "$dest/share/argon"
fi

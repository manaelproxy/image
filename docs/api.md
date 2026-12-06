# API conventions

Shared conventions for the public packages. A package's own documentation is the contract for its types, errors, supported behaviour and resource limits. A change to one package updates that documentation. A change to a convention on this page updates this page. Neither change is made by appending the detail to the README.

The packages follow `image/jpeg` and `image/png`.

```go
func Decode(r io.Reader) (image.Image, error)
func DecodeConfig(r io.Reader) (image.Config, error)
func Encode(w io.Writer, m image.Image, o *Options) error
```

`jpegxl.RecompressJPEG` and `jpegxl.ReconstructJPEG` take a reader and a writer and no options: the file decides what is written, and the result is bytes rather than an `image.Image`. `avif.DecodeFrameConfig` reports the coded frame before the transformative properties that `DecodeConfig` reports the size after, because `Decode` decodes the whole frame before it crops it.

## Registration

`webp`, `avif` and `jpegxl` register their format in `init`, so a blank import makes `image.Decode` read it. Each package's documentation states the magic it registers.

`golang.org/x/image/webp` registers the same name and magic as `webp`. `image.Decode` uses the first registration whose magic matches, which the Go specification's initialization order makes `golang.org/x/image/webp`. A program that links both calls `webp.Decode` where this module's checks matter.

`png` registers nothing. A PNG file starts with the signature `image/png` registers, and `image.Decode` reads it with `image/png`, whose `Decode` is `png.Decode`: the default image of an APNG file, and the samples of an HDR PNG file without its colour chunks.

`ultrahdr` registers nothing, for the same reason. An Ultra HDR file starts with the JPEG signature, and `image.Decode` reads the primary image, the SDR rendition. `ultrahdr.DecodeAll` reads the gain map.

## Options, bounds and alpha

`Encode` and `EncodeAll` accept a nil `*Options`. For WebP, AVIF and JPEG XL that is lossy at `DefaultQuality`, 75, as in `image/jpeg`. `Quality` ranges from 1 to 100, and out-of-range values are clamped, so a zero `Quality` means 1. WebP and JPEG XL offer `Lossless`, which ignores `Quality`.

PNG is lossless. `png.Options` holds the `CompressionLevel` of `image/png`, and `ReduceFrames` for `EncodeAll`. A nil `*Options` means `png.DefaultCompression` and frames written as they are given. The compression constants are aliases of `image/png`'s, so a caller need not import both.

`avif.Options.MaxGoroutines` is the only option that sets a goroutine limit. The bytes written do not depend on it. No decoder takes options.

`Encode` accepts any image from 1 × 1 to the format's maximum, whose bounds need not start at the origin, and returns a `FormatError` for a nil or larger image before writing anything. `Decode` returns an image whose bounds start at the origin. The maximum is in the package documentation.

Alpha is preserved when present. An image whose alpha is fully opaque is encoded without an alpha channel. Lossy WebP and AVIF code alpha losslessly. Lossless WebP keeps the colour of fully transparent pixels, as `image/png` does. Lossy WebP replaces that colour.

## Errors

Malformed input returns a `FormatError`. Valid input that uses a feature outside the package's scope returns an `UnsupportedError`. Both are string types, as in `image/png`. A truncated stream returns `io.ErrUnexpectedEOF`. Errors from the `io.Reader` or `io.Writer` are returned as is.

`png.Decode`, `DecodeConfig` and `Encode` return the errors of `image/png` as the package's types, with the same messages. What `DecodeHDR` rejects that `Decode` may accept is in the `png` documentation.

## Metadata

The encoders write the ICC profile, Exif and XMP the caller gives, and `DecodeAll` (and, where the package has them, `DecodeHDR`) returns what the file holds. Keeping the metadata is the library's job. Dropping it is the caller's choice.

The fields are `[]byte` values named `ICCProfile`, `Exif` and `XMP`. They are passed through: not parsed, applied or rewritten, and the pixels are not converted to or from the profile. No package applies an Exif or XMP orientation. A caller that rotates the pixels passes metadata whose orientation it has reset, or none.

`Exif` is the TIFF-structured data starting at the byte-order mark, without the `Exif\0\0` identifier JPEG puts before it. `XMP` is the serialized packet in UTF-8. An empty field means no metadata.

The layout in the file, the 16 MiB bound, and the one rewrite — Ultra HDR XMP merged with the gain-map directory — are in each package's documentation. An animation carries metadata on the `Animation`, not on `Options`, so a file read with `DecodeAll` is written again with `EncodeAll`.

## Animation

Animated WebP and PNG follow `image/gif`: `DecodeAll` returns each frame as it is coded, a rectangle of the canvas with its duration and its blending and disposal, and `Canvases` assembles the canvas a viewer displays. Frames as coded keep memory in proportion to the input. Whole canvases would cost the canvas size for every frame.

`EncodeAll` for WebP writes each frame as it is given and makes no choice of rectangle, blending or disposal. `png.EncodeAll` does the same unless `Options.ReduceFrames` is set.

AVIF image sequences and JPEG XL animations have no per-frame rectangle in the value `DecodeAll` returns. Each frame is a whole image, and there is no `Canvases`. JPEG XL frames are coalesced, as `djxl` decodes an animation by default. AVIF durations and the loop count come from the track. `EncodeAll` for both writes the frames it is given; JPEG XL crops each frame after the first to the rectangle that changed, by the fixed rule [PATENTS.md](../PATENTS.md) records.

`Decode` and `DecodeConfig` return an `UnsupportedError` for an animation. The package documentation lists the other values that do.

## HDR colour

The colour handling that HDR renditions share is `internal/hdrcolor`. `ultrahdr.LinearImage`, `png.LinearImage`, `avif.LinearImage` and `jpegxl.LinearImage` expose it. It is written from ITU-R BT.2100, BT.709 and Report ITU-R BT.2408, CSS Color Module Level 4, ITU-T T.871 and, for its tone curve, Reinhard et al. (2002), as [CONTRIBUTING.md](../CONTRIBUTING.md) lists under "HDR colour".

Samples are linear light, relative to SDR white, which is 1.0, in the BT.709, Display P3 or BT.2100 primaries, all with the D65 white point. Other primaries are rejected. PQ and HLG carry absolute luminance, so the conversions take the luminance of SDR white, usually `ReferenceWhite`, 203 cd/m². HLG also takes the nominal peak of the display its OOTF renders for, usually 1000 cd/m².

Nothing is clipped or tone-mapped implicitly. `ConvertPrimaries` converts the gamut in linear light and keeps colours outside the new gamut. `ToneMap` compresses luminance into the SDR range without clipping. `SRGB`, `PQ` and `HLG` clip to what their signal carries and return how many samples they clipped. The SDR rendition of an HDR image is `ToneMap`, then `ConvertPrimaries` to the SDR primaries, then `SRGB`.

`ToneMap(headroom)` applies the global operator of Reinhard et al. (2002) to the luminance of each pixel, `Y·(1 + Y/headroom²)/(1 + Y)`, and scales the channels with it. The curve is the same for every image. libultrahdr applies the same curve to the greatest channel instead, which [PATENTS.md](../PATENTS.md) explains this package does not. The method comment on each `LinearImage.ToneMap` states the same operator.

A sample that is NaN or infinite is an error, not a colour. `ConvertPrimaries` and `ToneMap` check every sample, and every result, before changing any, so an error leaves the image as it was. Samples are computed in float64 and stored as float32. A `LinearImage` has no alpha: the conversions take the colour of each pixel without it, and the encoders return opaque images.

What each format stores beside the samples — `cICP`, `mdcv`, `clli`, a gain map — is in that package's documentation. Mastering-display and content-light metadata are returned, not applied.

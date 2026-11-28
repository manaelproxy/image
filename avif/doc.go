// Package avif will implement an AVIF image decoder and encoder.
//
// AVIF stores AV1 intra frames in a HEIF (ISO/IEC 23008-12) container and is
// specified by the AV1 Image File Format; the coded image is specified by
// the AV1 Bitstream & Decoding Process Specification. The package is planned
// to cover still images only. The API follows image/jpeg and image/png:
// Decode, DecodeConfig and Encode, with the "avif" format registered through
// image.RegisterFormat. See the repository README for the full scope,
// limitations and API conventions.
//
// Nothing is implemented yet, so the package exports no identifiers.
package avif

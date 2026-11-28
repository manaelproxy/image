// Package webp will implement a WebP image decoder and encoder.
//
// WebP is specified by RFC 9649. The package is planned to cover still
// images: lossy (VP8) and lossless (VP8L) bitstreams, and alpha in both. The
// API follows image/jpeg and image/png: Decode, DecodeConfig and Encode,
// with the "webp" format registered through image.RegisterFormat. See the
// repository README for the full scope, limitations and API conventions.
//
// Nothing is implemented yet, so the package exports no identifiers.
package webp

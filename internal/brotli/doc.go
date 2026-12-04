// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

// Package brotli implements a decoder of the Brotli compressed data
// format, RFC 7932, for the Brotli-compressed boxes of JPEG XL files.
//
// Decode decompresses a whole stream held in memory: the stream header,
// Section 9.1, and the meta-blocks, Sections 9.2 and 9.3, by the decoding
// algorithm of Section 10, with the prefix codes of Section 3, the
// distances of Section 4, the insert and copy lengths of Section 5, the
// block switches of Section 6, the context modelling of Section 7 and the
// static dictionary and its word transformations of Section 8. Section 9.3
// is read as erratum 6977 corrects it, as Section 10 has it, so that a
// command whose distance is implicit reads no distance block switch.
//
// # Untrusted input
//
// The decoder takes untrusted input: a malformed stream returns a
// FormatError and a truncated one io.ErrUnexpectedEOF, and neither may
// make it panic or loop. What it allocates is bounded by the limit that
// the caller gives Decode and a fixed amount:
//
//   - The uncompressed data, which the decoder keeps whole as the window
//     of backward references, grows as it is decoded and never beyond the
//     limit. A meta-block whose length, MLEN, would take it past the
//     limit returns an UnsupportedError before it is decoded, as Section
//     12 advises.
//   - The prefix codes and context maps of a meta-block are bounded by the
//     format: at most 256 block types and prefix codes in each category,
//     and alphabets of at most 704 symbols with codes of at most 15 bits,
//     and are reused from one meta-block to the next.
//   - An uncompressed meta-block is copied from the stream only once its
//     MLEN bytes are known to be there, and the bytes of a metadata
//     meta-block are skipped.
//
// The checks of Sections 3 to 10 that a decoder can make are made: a
// stream is rejected for the reserved window size, non-zero padding or
// fill bits, an MLEN or MSKIPLEN whose last nibble or byte is a needless
// zero, prefix codes that do not fill their code space or repeat a
// symbol, runs past the end of an alphabet or a context map, distances
// that resolve to zero or less, dictionary references of a length or
// transform that does not exist, and lengths past the end of a
// meta-block. Bytes after the last meta-block are rejected too, since a
// box that holds a stream holds nothing else.
//
// # Static dictionary
//
// dictionary.bin is the static dictionary of RFC 7932, Appendix A, and
// the tables of values in dictionary.go, context.go and length.go are
// those of RFC 7932, which the IETF Trust licenses as Code Components:
//
//	Copyright (c) 2016 IETF Trust and the persons identified as authors
//	of the code. All rights reserved. Redistribution and use in source
//	and binary forms, with or without modification, is permitted
//	pursuant to, and subject to the license terms contained in, the
//	Revised BSD License set forth in Section 4.c of the IETF Trust's
//	Legal Provisions Relating to IETF Documents
//	(https://trustee.ietf.org/license-info).
package brotli

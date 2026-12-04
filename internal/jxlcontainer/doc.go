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

// Package jxlcontainer reads and writes the file format of JPEG XL: a
// naked codestream, or the box-based container that holds a codestream
// with metadata. It does not read the codestream itself.
//
// ISO/IEC 18181-2, which specifies the file format, is not used, for the
// reason CONTRIBUTING.md gives. The package follows the article by Sneyers
// et al., "The JPEG XL Image Coding System" (arXiv 2506.05987, 2025),
// cited by section, for what the boxes are, and libjxl for their layout
// and the rules that its decoder enforces, cited by file and function.
// Where the Reader is stricter than libjxl's decoder, the comment on the
// check says so.
//
// # The file format
//
// A file is either a naked codestream, which begins with the codestream
// signature 0xff 0x0a, or a sequence of boxes that begins with a signature
// box of 12 bytes (Sneyers et al. 2025, Section 2.1.2). The codestream is
// either in one 'jxlc' box, or split across 'jxlp' boxes whose
// concatenation it is (Section 2.4.5), so that metadata can come between
// a preview and the rest of the image. Boxes of other types hold Exif,
// XMP and JUMBF metadata (Section 2.4.1), a Brotli-compressed box
// (Section 2.4.2), JPEG reconstruction data (Section 2.4.3), or anything
// else, which a reader skips (Section 11.2). A 'jxll' box declares the
// level of the codestream, 5 when there is none (Section 2.4.6).
//
// # Reading
//
// A Reader returns the codestream as one contiguous stream, signature
// included, from a naked codestream or from its box or boxes, reading the
// file as its caller reads the codestream. It returns the level and the
// other boxes, with their raw payload, or skips them. It does not
// decompress 'brob' boxes, since neither the standard library nor
// golang.org/x has a Brotli decoder, and it does not check the codestream,
// not even its signature, inside a box.
//
// A Reader takes untrusted input. A file that breaks the rules below
// returns a FormatError, one that ends before them io.ErrUnexpectedEOF,
// and a valid file outside the scope of the package an UnsupportedError:
//
//   - The signature box comes first and the 'ftyp' box second, with the
//     major brand 'jxl ' and a minor version of 0 or 1. Neither recurs.
//   - Box sizes are at least the size of their header; a size of 0
//     extends a box to the end of the file. A 64-bit size of 0 is
//     rejected.
//   - The codestream is in one 'jxlc' box or in 'jxlp' boxes, not both.
//     The indices of the 'jxlp' boxes count from 0 and the last has the
//     last-box flag; no codestream box follows it. 'jxlp' boxes out of
//     order, which a file of version 1 may have, are unsupported.
//   - A 'jxll' box, of one byte, level 5 or 10, comes at most once, and
//     before the codestream. A 'jbrd' box comes at most once, before the
//     codestream or between two of its 'jxlp' boxes, and not after a
//     'jxlc' box or the last 'jxlp' box.
//   - A 'brob' box holds at least the type of the box it compresses, and
//     that type does not begin with "jxl" and is not 'jbrd' or 'brob'.
//
// Nothing is allocated from a size read from the file: a box whose
// payload is kept is read a chunk at a time, so that it costs no more
// memory than the bytes present, and sizes are kept in 64 bits, so that
// their arithmetic cannot overflow. Boxes do not nest, since the payload
// of a 'brob' box is not decompressed. A Reader keeps at most MaxBoxes
// boxes, so that a file of empty boxes cannot cost more memory than its
// own size many times over.
//
// # Writing
//
// Write writes a codestream in the container format, in one 'jxlc' box
// or split into 'jxlp' boxes, with an optional 'jxll' box and other boxes
// before it, checking everything before it writes anything so that a
// Reader returns the same codestream, level and boxes.
package jxlcontainer

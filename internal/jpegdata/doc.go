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

// Package jpegdata parses a JPEG file into its quantised DCT coefficients
// and everything else that writes the same file again byte for byte, and
// writes a JPEG file from them. It is the model that recompression of a
// JPEG file into JPEG XL codes, as a VarDCT frame of the coefficients and
// the reconstruction data of a 'jbrd' box, and that reconstruction from
// JPEG XL writes back. It neither decodes pixels nor compresses.
//
// The file is read and written from ITU-T T.81 (1992), cited by section.
// What is recorded besides the coefficients, and the choices that the
// writer makes where the file does not record them, are those of
// libjxl's JPEGData (lib/jxl/jpeg/jpeg_data.h), its reader
// (lib/jxl/jpeg/enc_jpeg_data_reader.cc) and its writer
// (lib/jxl/jpeg/dec_jpeg_data_writer.cc), cited by file and function, so
// that a JPEG reconstructed from a JPEG XL file is written as libjxl
// writes it. libjxl's code is not copied.
//
// # Model
//
// A JPEG holds the frame header and the coefficients of each component,
// the segments in the order of the file, the bytes between segments,
// which are fill bytes before a marker or bytes that are no segment, and
// the bytes after EOI. The Huffman coding of the coefficients is
// determined by them and the Huffman tables, but for three choices that
// an encoder makes and that are recorded:
//
//   - The bits that fill the last byte of each run of coded data, at the
//     end of a scan and of each restart interval, which T.81 has an
//     encoder set to ones (Section F.1.2.3).
//   - The blocks of a progressive AC scan before which an encoder ended
//     an end-of-band run that it could have extended (Section G.1.2.2):
//     the writer extends every run until a block has a coefficient to
//     code or the run reaches its longest, 32767 blocks.
//   - ZRL symbols after the last non-zero coefficient of a block, before
//     its end of band or the end of the block, which T.81's procedures do
//     not write.
//
// Decode writes the file again from the JPEG it parsed and compares the
// two, so that a JPEG it returns is known to write the file it came
// from.
//
// # Untrusted input
//
// Decode takes untrusted input. A file that is malformed returns a
// FormatError, one that ends early io.ErrUnexpectedEOF, and a valid file
// that the model cannot hold an UnsupportedError:
//
//   - The lossless, hierarchical and arithmetic-coded processes, samples
//     of 12 bits, a DNL marker, the reserved JPG markers and more than
//     four components are not supported, nor a second DRI segment, which
//     the model of libjxl does not hold, nor a progressive scan of Al
//     above 10, which libjxl's reader rejects.
//   - A refinement scan with a ZRL symbol before its end of band is not
//     supported, since the writer does not write it, as libjxl's does
//     not; nor is any other file that the writer would not write again.
//   - Segments must have the lengths and parameters that T.81 gives
//     them, and Huffman tables codes that fit their lengths with the code
//     of all ones of the longest length unused. Scans must follow T.81,
//     Section G.1.1.1, in a progressive frame: a DC scan codes no AC
//     coefficient, an AC scan one component, and each scan after the
//     first of a coefficient lowers Al by one.
//
// Bytes between segments are kept as libjxl's reader keeps them: a byte
// pair 0xff 0x00, 0xff 0xff, 0xff 0xd8 or 0xff followed by a code below
// 0xc0 starts no segment, and the bytes up to the next marker are kept
// as they are.
//
// Decode allocates the coefficients of the frame once it has read the
// frame header, after checking their number against the limit that the
// caller gives and against what an int counts; every other allocation grows with the bytes read. No
// file may make it panic or loop. FrameSize parses a file up to the end
// of its frame header, without allocating the coefficients, so that a
// caller bounds the size of the frame before Decode allocates them.
//
// # Writing
//
// Encode writes a JPEG that it is given, as one that Decode returns or
// one built from the reconstruction data of a JPEG XL file, which is
// untrusted. It checks the JPEG as it writes it and returns a
// FormatError, rather than panicking, for one that it cannot write.
package jpegdata

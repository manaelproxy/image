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

package brotli

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// fuzzLimit bounds what the fuzz target decompresses, so that a stream
// that expands to the 16 MiB of a meta-block does not slow the search
// down.
const fuzzLimit = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, n := range []int{0, 1, 300} {
		f.Add(trivial(randomBytes(n, uint64(n))))
	}
	data, _ := compressedStream()
	f.Add(data)
	data, _ = blocksStream()
	f.Add(data)
	f.Add(expandStream(1000))
	f.Fuzz(func(t *testing.T, data []byte) {
		out, err := Decode(data, fuzzLimit)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			if !errors.As(err, &fe) && !errors.As(err, &ue) && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("error of an unexpected type: %v", err)
			}
			if out != nil {
				t.Fatalf("%d bytes returned with %v", len(out), err)
			}
			return
		}
		if len(out) > fuzzLimit {
			t.Fatalf("%d bytes decoded, more than the limit", len(out))
		}
		// The same stream decodes alike at a limit of its length, and
		// one byte below it fails.
		again, err := Decode(data, len(out))
		if err != nil || !bytes.Equal(again, out) {
			t.Fatalf("at a limit of %d bytes: %d bytes, %v", len(out), len(again), err)
		}
		if len(out) > 0 {
			if _, err := Decode(data, len(out)-1); !errors.As(err, new(UnsupportedError)) {
				t.Fatalf("at a limit of %d bytes: %v, want an UnsupportedError", len(out)-1, err)
			}
		}
	})
}

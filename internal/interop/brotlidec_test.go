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

//go:build interop

package interop

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"testing"

	"manael.org/x/image/internal/brotli"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxlcontainer"
)

// brotliInputs are the metadata that TestBrotliDecodeCjxl has cjxl
// compress, chosen for the parts of Brotli that an encoder uses for each:
// words and markup for the static dictionary and the UTF8 context mode,
// text of several scripts for UTF-8 sequences, slowly varying 16-bit
// integers for the Signed context mode, random bytes that do not
// compress, for uncompressed meta-blocks, and text long enough for
// several meta-blocks, block switches and long distances.
func brotliInputs() map[string][]byte {
	rng := rand.New(rand.NewPCG(400, 7932))
	words := strings.Fields("the of and to in is that for it as was with be by on not this are or from at which but have an they you were there would their will more when who time these two may then do first any now such like over even most made after also did many before must through back years where much your way well down should because each just those people how too little state good very make world still own see work long get here between both life being under never day same another know while last might great old year off come since against go came right used take three")
	text := func(n int, extra ...string) []byte {
		var b strings.Builder
		b.WriteString(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">`)
		for i := 0; b.Len() < n; i++ {
			fmt.Fprintf(&b, `<rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" dc:title="`)
			for range 6 + rng.IntN(6) {
				if len(extra) > 0 && rng.IntN(4) == 0 {
					b.WriteString(extra[rng.IntN(len(extra))])
				} else {
					b.WriteString(words[rng.IntN(len(words))])
				}
				b.WriteByte(' ')
			}
			fmt.Fprintf(&b, `" dc:index="%d"/>`+"\n", i*37%101)
		}
		b.WriteString(`</rdf:RDF></x:xmpmeta>`)
		return []byte(b.String())
	}
	signed := make([]byte, 0, 1<<17)
	v := int16(0)
	for len(signed) < cap(signed) {
		v += int16(rng.IntN(7) - 3)
		signed = binary.LittleEndian.AppendUint16(signed, uint16(v))
	}
	random := make([]byte, 70000)
	for i := range random {
		random[i] = byte(rng.Uint32())
	}
	return map[string][]byte{
		"tiny":    []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`),
		"words":   text(4 << 10),
		"scripts": text(16<<10, "名古屋城", "Brötchen", "Ελληνικά", "русский", "हिन्दी", "😀"),
		"signed":  signed,
		"random":  random,
		"long":    text(1 << 20),
	}
}

// TestBrotliDecodeCjxl checks that internal/brotli decompresses the
// 'brob' boxes that cjxl writes, at each Brotli effort from 0 to 11, to
// the Exif and XMP given to it.
func TestBrotliDecodeCjxl(t *testing.T) {
	in := inputPNG(t, imagetest.Corpus()[1].Image)
	for name, data := range brotliInputs() {
		dir := t.TempDir()
		writeFile(t, dir, "xmp.xml", data)
		// An 'Exif' box holds a 4-byte offset before the Exif data,
		// which libjxl adds.
		exif := append([]byte("MM\x00\x2a\x00\x00\x00\x08"), data...)
		writeFile(t, dir, "exif.bin", exif)
		for effort := range 12 {
			t.Run(fmt.Sprintf("%s/effort-%d", name, effort), func(t *testing.T) {
				file := cjxlEncode(t, dir, in, "-d", "1", fmt.Sprintf("--brotli_effort=%d", effort), "-x", "exif=exif.bin", "-x", "xmp=xmp.xml")
				z, err := jxlcontainer.NewReader(bytes.NewReader(file), true)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := io.ReadAll(z); err != nil {
					t.Fatal(err)
				}
				want := map[string][]byte{"Exif": append([]byte{0, 0, 0, 0}, exif...), "xml ": data}
				found := 0
				for _, b := range z.Boxes() {
					if b.Type != jxlcontainer.TypeBrotli {
						continue
					}
					typ := string(b.Data[:4])
					got, err := brotli.Decode(b.Data[4:], 16<<20)
					if err != nil {
						t.Fatalf("'brob' box of %q: %v", typ, err)
					}
					if !bytes.Equal(got, want[typ]) {
						t.Errorf("'brob' box of %q decompressed to %d bytes, which differ from the %d given", typ, len(got), len(want[typ]))
					}
					found++
				}
				if found != 2 {
					t.Errorf("%d 'brob' boxes, want 2", found)
				}
			})
		}
	}
}

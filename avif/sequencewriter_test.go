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

package avif

import (
	"encoding/binary"
	"slices"

	"manael.org/x/image/internal/heif"
)

// writeSequence writes the image sequence s as a file of the 'avis' brand
// with no image item, so that a test changes a sequence that heif.Read
// returns and decodes it again: a 'moov' box of the colour track and the
// alpha track, linked by an 'auxl' reference and, if s is premultiplied,
// a 'prem' reference, each of an 'av01' sample entry with the size and
// 'av1C' of the track, an 'stss' box unless every sample is a sync
// sample, and an edit list repeated for LoopCount 0 or more than 1. The
// samples follow in one chunk of the 'mdat' box. The colour information
// and the ICC profile are not written.
func writeSequence(s *heif.Sequence) []byte {
	box := func(typ string, parts ...[]byte) []byte {
		n := 8
		for _, p := range parts {
			n += len(p)
		}
		return slices.Concat(binary.BigEndian.AppendUint32(nil, uint32(n)), []byte(typ), slices.Concat(parts...))
	}
	u32 := func(vs ...uint32) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.BigEndian.AppendUint32(b, v)
		}
		return b
	}
	u16 := func(vs ...uint16) []byte {
		var b []byte
		for _, v := range vs {
			b = binary.BigEndian.AppendUint16(b, v)
		}
		return b
	}
	flag := func(v bool, bit uint) byte {
		if v {
			return 1 << bit
		}
		return 0
	}
	trak := func(id uint32, tr *heif.Track, alpha bool, offset uint32) []byte {
		c := &tr.Config
		av1C := box("av1C", []byte{
			0x81, c.SeqProfile<<5 | c.SeqLevelIdx0,
			flag(c.SeqTier0, 7) | flag(c.HighBitdepth, 6) | flag(c.TwelveBit, 5) | flag(c.Monochrome, 4) |
				flag(c.ChromaSubsamplingX, 3) | flag(c.ChromaSubsamplingY, 2) | c.ChromaSamplePosition,
			0,
		})
		entry := slices.Concat(make([]byte, 6), u16(1, 0, 0), u32(0, 0, 0), u16(uint16(tr.Width), uint16(tr.Height)),
			u32(0x00480000, 0x00480000, 0), u16(1), make([]byte, 32), u16(0x0018, 0xffff), av1C)
		var duration uint32
		sizes := u32(0, uint32(len(tr.Samples)))
		var stts, stss []byte
		all := true
		for i, sm := range tr.Samples {
			sizes = append(sizes, u32(uint32(len(sm.Data)))...)
			stts = append(stts, u32(1, sm.Duration)...)
			duration += sm.Duration
			if sm.Sync {
				stss = append(stss, u32(uint32(i+1))...)
			} else {
				all = false
			}
		}
		handler, tref := "pict", []byte(nil)
		if alpha {
			handler = "auxv"
			entry = append(entry, box("auxi", u32(0), []byte(heif.AlphaAuxType), []byte{0})...)
			tref = box("tref", box("auxl", u32(1)))
		} else if s.Premultiplied {
			tref = box("tref", box("prem", u32(2)))
		}
		stbl := slices.Concat(
			box("stsd", u32(0, 1), box("av01", entry)),
			box("stts", u32(0, uint32(len(tr.Samples))), stts),
			box("stsc", u32(0, 1, 1, uint32(len(tr.Samples)), 1)),
			box("stsz", u32(0), sizes),
			box("stco", u32(0, 1, offset)),
		)
		if !all {
			stbl = append(stbl, box("stss", u32(0, uint32(len(stss)/4)), stss)...)
		}
		tkhdDuration := duration
		var edts []byte
		if s.LoopCount != 1 {
			tkhdDuration = duration * uint32(s.LoopCount)
			if s.LoopCount == 0 {
				tkhdDuration = 0xffffffff
			}
			edts = box("edts", box("elst", u32(1, 1), u32(duration, 0), u16(1, 0)))
		}
		matrix := u32(0x00010000, 0, 0, 0, 0x00010000, 0, 0, 0, 0x40000000)
		return box("trak",
			box("tkhd", u32(3, 0, 0, id, 0, tkhdDuration, 0, 0), u16(0, 0, 0, 0), matrix, u32(uint32(tr.Width)<<16, uint32(tr.Height)<<16)),
			tref, edts,
			box("mdia",
				box("mdhd", u32(0, 0, 0, tr.Timescale, duration), u16(0x55c4, 0)),
				box("hdlr", u32(0, 0), []byte(handler), u32(0, 0, 0), []byte{0}),
				box("minf",
					box("vmhd", u32(1), u16(0, 0, 0, 0)),
					box("dinf", box("dref", u32(0, 1), box("url ", u32(1)))),
					box("stbl", stbl))))
	}
	ftyp := box("ftyp", []byte("avis"), u32(0), []byte("avisavifmsf1miaf"))
	moov := func(offset uint32) []byte {
		// The movie timescale is that of the colour track, so that the
		// durations of the edit list and the track header are those
		// of the media.
		p := box("mvhd", u32(0, 0, 0, s.Color.Timescale, 0), make([]byte, 80))
		p = append(p, trak(1, &s.Color, false, offset)...)
		if s.Alpha != nil {
			for _, sm := range s.Color.Samples {
				offset += uint32(len(sm.Data))
			}
			p = append(p, trak(2, s.Alpha, true, offset)...)
		}
		return box("moov", p)
	}
	// The offsets are 32-bit fields, so the size of the 'moov' box does
	// not change with them.
	offset := uint32(len(ftyp) + len(moov(0)) + 8)
	var data []byte
	for _, tr := range []*heif.Track{&s.Color, s.Alpha} {
		if tr == nil {
			continue
		}
		for _, sm := range tr.Samples {
			data = append(data, sm.Data...)
		}
	}
	return slices.Concat(ftyp, moov(offset), box("mdat", data))
}

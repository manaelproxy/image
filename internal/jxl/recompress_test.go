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

package jxl

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"manael.org/x/image/internal/jpegdata"
)

// TestExifOrientation checks the orientation that exifOrientation reads
// from an Exif, which is 1 unless the first IFD holds an entry of the
// tag 274, of type SHORT and count 1, whose value is from 1 to 8.
func TestExifOrientation(t *testing.T) {
	edited := func(b []byte, at int, v ...byte) []byte {
		b = slices.Clone(b)
		copy(b[at:], v)
		return b
	}
	mm := testExif("MM", 6)
	tests := []struct {
		name string
		exif []byte
		want uint32
	}{
		{"big-endian", mm, 6},
		{"little-endian", testExif("II", 8), 8},
		{"orientation 1", testExif("MM", 1), 1},
		{"orientation 0", testExif("MM", 0), 1},
		{"orientation 9", testExif("MM", 9), 1},
		{"type LONG", edited(mm, 13, 4), 1},
		{"count 2", edited(mm, 17, 2), 1},
		{"other tag", edited(mm, 11, 0x13), 1},
		{"second entry", edited(slices.Concat(mm[:10], mm[10:22], mm[10:]), 9, 2, 0x01, 0x13), 6},
		{"byte order", edited(mm, 0, 'X'), 1},
		{"IFD offset 4", edited(mm, 4, 0, 0, 0, 4), 1},
		{"IFD past the end", edited(mm, 4, 0, 0, 0, 200), 1},
		{"entry cut", mm[:21], 1},
		{"short", mm[:11], 1},
		{"empty", nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := exifOrientation(tt.exif); got != tt.want {
				t.Errorf("orientation %d, want %d", got, tt.want)
			}
		})
	}
}

// TestJPEGAppMetadata checks how jpegAppMetadata marks the APPn segments
// of a JPEG file and what it takes from them: the ICC profile of chunks
// 1 to n in order, the first Exif and the first XMP that hold more than
// their tag, and no other segment.
func TestJPEGAppMetadata(t *testing.T) {
	icc := testICCProfile(100, "RGB ")
	exif := append([]byte("Exif\x00\x00"), testExif("MM", 3)...)
	xmp := []byte("http://ns.adobe.com/xap/1.0/\x00<x/>")
	tests := []struct {
		name      string
		segments  []testSegment
		types     []appMarkerType
		icc       []byte
		exif, xmp []byte
		err       bool
	}{
		{"none", nil, nil, nil, nil, nil, false},
		{"all", []testSegment{
			{0xe1, xmp}, {0xe2, iccChunk(1, 3, icc[:10])}, {0xe1, exif},
			{0xe2, iccChunk(2, 3, icc[10:60])}, {0xe2, iccChunk(3, 3, icc[60:])},
		}, []appMarkerType{appXMP, appICC, appExif, appICC, appICC}, icc, exif[6:], xmp[29:], false},
		{"second Exif and XMP", []testSegment{{0xe1, exif}, {0xe1, xmp}, {0xe1, exif}, {0xe1, xmp}},
			[]appMarkerType{appExif, appXMP, appUnknown, appUnknown}, nil, exif[6:], xmp[29:], false},
		{"tags only", []testSegment{{0xe1, exif[:6]}, {0xe1, xmp[:29]}, {0xe1, exif}},
			[]appMarkerType{appUnknown, appUnknown, appExif}, nil, exif[6:], nil, false},
		{"tags in other segments", []testSegment{{0xe2, exif}, {0xe1, iccChunk(1, 1, icc)}, {0xe3, xmp}},
			[]appMarkerType{appUnknown, appUnknown, appUnknown}, nil, nil, nil, false},
		{"ICC chunk 2 first", []testSegment{{0xe2, iccChunk(2, 2, icc)}, {0xe2, iccChunk(1, 2, icc)}}, nil, nil, nil, nil, true},
		{"ICC chunk counts", []testSegment{{0xe2, iccChunk(1, 2, icc)}, {0xe2, iccChunk(2, 3, icc)}}, nil, nil, nil, nil, true},
		{"ICC chunk missing", []testSegment{{0xe2, iccChunk(1, 2, icc)}}, nil, nil, nil, nil, true},
		{"ICC chunk of no count", []testSegment{{0xe2, []byte("ICC_PROFILE\x00\x01")}}, nil, nil, nil, nil, true},
		{"empty ICC profile", []testSegment{{0xe2, iccChunk(1, 1, nil)}}, nil, nil, nil, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j := &jpegdata.JPEG{}
			for _, s := range tt.segments {
				j.Markers = append(j.Markers, s.marker)
				j.Apps = append(j.Apps, s.payload)
			}
			md, err := jpegAppMetadata(j)
			var ue UnsupportedError
			if tt.err {
				if !errors.As(err, &ue) {
					t.Fatalf("returned %v, want an UnsupportedError", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			types := tt.types
			if types == nil {
				types = []appMarkerType{}
			}
			if !slices.Equal(md.types, types) {
				t.Errorf("types %v, want %v", md.types, types)
			}
			if !bytes.Equal(md.icc, tt.icc) || !bytes.Equal(md.exif, tt.exif) || !bytes.Equal(md.xmp, tt.xmp) {
				t.Errorf("ICC %d bytes, Exif %q, XMP %q", len(md.icc), md.exif, md.xmp)
			}
		})
	}
}

// TestJPEGColorTransform checks the colour transform that
// jpegColorTransform chooses for a JPEG file of three components: none
// for a file that the first Adobe APP14 segment marks as RGB, or, without
// one, whose components are named R, G and B, unless an APP0 segment
// marks it as JFIF, and YCbCr otherwise.
func TestJPEGColorTransform(t *testing.T) {
	adobe := func(transform byte) testSegment {
		return testSegment{0xee, []byte{'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, transform}}
	}
	rgb := []int{'R', 'G', 'B'}
	tests := []struct {
		name     string
		ids      []int
		segments []testSegment
		want     ColorTransform
	}{
		{"YCbCr", nil, nil, ColorTransformYCbCr},
		{"R, G and B", rgb, nil, ColorTransformNone},
		{"Adobe 0", nil, []testSegment{adobe(0)}, ColorTransformNone},
		{"Adobe 1", rgb, []testSegment{adobe(1)}, ColorTransformYCbCr},
		{"first Adobe", nil, []testSegment{adobe(0), adobe(1)}, ColorTransformNone},
		{"short Adobe", rgb, []testSegment{{0xee, []byte("Adobe")}}, ColorTransformNone},
		{"JFIF", rgb, []testSegment{{0xe0, []byte("JFIF\x00")}, adobe(0)}, ColorTransformYCbCr},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j := &jpegdata.JPEG{Components: make([]jpegdata.Component, 3)}
			for i := range j.Components {
				j.Components[i].ID = i + 1
				if tt.ids != nil {
					j.Components[i].ID = tt.ids[i]
				}
			}
			for _, s := range tt.segments {
				j.Markers = append(j.Markers, s.marker)
				j.Apps = append(j.Apps, s.payload)
			}
			if got := jpegColorTransform(j); got != tt.want {
				t.Errorf("colour transform %d, want %d", got, tt.want)
			}
		})
	}
}

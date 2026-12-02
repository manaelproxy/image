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

package ultrahdr

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"manael.org/x/image/internal/gainmap"
)

// The XMP namespaces that Ultra HDR uses: hdrgm, Ultra HDR v1.1, "HDR Gain
// map metadata", and Container and Item, "GContainer details".
const (
	nsRDF       = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsHDRGM     = "http://ns.adobe.com/hdr-gain-map/1.0/"
	nsContainer = "http://ns.google.com/photos/1.0/container/"
	nsItem      = "http://ns.google.com/photos/1.0/container/item/"
)

var (
	rdfDescription     = xml.Name{Space: nsRDF, Local: "Description"}
	rdfSeq             = xml.Name{Space: nsRDF, Local: "Seq"}
	rdfLi              = xml.Name{Space: nsRDF, Local: "li"}
	containerDirectory = xml.Name{Space: nsContainer, Local: "Directory"}
	containerItem      = xml.Name{Space: nsContainer, Local: "Item"}
)

// xmpPacket is what the decoder reads from an XMP packet: the hdrgm
// properties and the GContainer directory.
type xmpPacket struct {
	// props holds the values of each hdrgm property by its local name:
	// one for a simple value, or the items of an rdf:Seq.
	props map[string][]string
	// items is the Container:Directory, if hasDirectory is set.
	items        []mediaItem
	hasDirectory bool
}

// mediaItem is a Container:Item of the directory, Ultra HDR v1.1, "Item
// element", with its Item attributes as text.
type mediaItem struct {
	fields map[string]string
}

// parseXMP reads an XMP packet. Its properties are read wherever RDF
// allows Ultra HDR to write them: an hdrgm property is an attribute of an
// rdf:Description element or an element directly inside one, and in the
// element form its value is its text or the rdf:li items of an rdf:Seq
// inside it ("HDR Gain map metadata" allows "an ordered array of Reals").
// The directory is the rdf:Seq inside a Container:Directory element, each
// rdf:li holding a Container:Item whose Item fields are its attributes or
// elements inside it, as libultrahdr writes it (generateXmpForPrimaryImage
// in jpegrutils.cpp). A property or a directory that appears twice is an
// error. Other properties and namespaces are ignored.
//
// encoding/xml reads no DTD and expands no entities beyond the five
// predefined ones, and the packet is at most the size of an APP1 segment.
func parseXMP(b []byte) (*xmpPacket, error) {
	p := &xmpPacket{props: map[string][]string{}}
	d := xml.NewDecoder(bytes.NewReader(b))
	var (
		stack []xml.Name
		// The hdrgm property element being read, at depth propDepth.
		prop      string
		propDepth int
		text      strings.Builder
		values    []string
		inLi      bool
		// The Container:Item being read, at depth itemDepth, and the
		// Item element inside it.
		item      *mediaItem
		itemDepth int
		field     string
	)
	set := func(name string, v []string) error {
		if _, ok := p.props[name]; ok {
			return FormatError(fmt.Sprintf("XMP property hdrgm:%s appears twice", name))
		}
		p.props[name] = v
		return nil
	}
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, FormatError("XMP packet: " + err.Error())
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var parent xml.Name
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			stack = append(stack, t.Name)
			depth := len(stack)
			switch {
			case prop != "":
				switch {
				case t.Name == rdfSeq && depth == propDepth+1 && values == nil:
					values = []string{}
				case t.Name == rdfLi && depth == propDepth+2 && values != nil:
					inLi = true
					text.Reset()
				default:
					return nil, FormatError(fmt.Sprintf("XMP property hdrgm:%s holds an unexpected element %s", prop, t.Name.Local))
				}
			case item != nil:
				if depth != itemDepth+1 || t.Name.Space != nsItem {
					return nil, FormatError(fmt.Sprintf("Container:Item holds an unexpected element %s", t.Name.Local))
				}
				field = t.Name.Local
				text.Reset()
			case t.Name == containerItem && parent == rdfLi && depth >= 4 &&
				stack[depth-3] == rdfSeq && stack[depth-4] == containerDirectory:
				item = &mediaItem{fields: map[string]string{}}
				itemDepth = depth
				for _, a := range t.Attr {
					if a.Name.Space == nsItem {
						item.fields[a.Name.Local] = a.Value
					}
				}
			case t.Name == containerDirectory:
				if p.hasDirectory {
					return nil, FormatError("XMP packet has two Container:Directory elements")
				}
				p.hasDirectory = true
			case t.Name.Space == nsHDRGM && parent == rdfDescription:
				prop, propDepth, values = t.Name.Local, depth, nil
				text.Reset()
			case t.Name == rdfDescription:
				for _, a := range t.Attr {
					if a.Name.Space == nsHDRGM {
						if err := set(a.Name.Local, []string{a.Value}); err != nil {
							return nil, err
						}
					}
				}
			}
		case xml.CharData:
			if prop != "" || field != "" {
				text.Write(t)
			}
		case xml.EndElement:
			depth := len(stack)
			stack = stack[:depth-1]
			switch {
			case prop != "" && depth == propDepth:
				v := values
				if v == nil {
					v = []string{text.String()}
				}
				if err := set(prop, v); err != nil {
					return nil, err
				}
				prop = ""
			case inLi && depth == propDepth+2:
				values = append(values, text.String())
				inLi = false
				text.Reset()
			case field != "" && depth == itemDepth+1:
				if _, ok := item.fields[field]; ok {
					return nil, FormatError(fmt.Sprintf("Container:Item has Item:%s twice", field))
				}
				item.fields[field] = text.String()
				field = ""
			case item != nil && depth == itemDepth:
				if p.hasDirectory {
					p.items = append(p.items, *item)
				}
				item = nil
			}
		}
	}
	return p, nil
}

// version returns hdrgm:Version, which Ultra HDR v1.1, "Signal of the
// format", makes the sign of an Ultra HDR primary image.
func (p *xmpPacket) version() (string, bool) {
	v, ok := p.props["Version"]
	if !ok || len(v) != 1 {
		return "", ok
	}
	return strings.TrimSpace(v[0]), true
}

// The values of Item:Semantic and Item:Mime that the decoder uses, Ultra
// HDR v1.1, "Item semantic values" and "Item MIME type values".
const (
	semanticPrimary = "Primary"
	semanticGainMap = "GainMap"
	mimeJPEG        = "image/jpeg"
)

// gainMapSpan returns where the GainMap item of the directory is in a
// file of n bytes whose primary image is primarySize bytes long, and
// whether the directory has one. Ultra HDR v1.1, "Item element":
//
//	The location of media item resources in the container is determined
//	by summing the length of the primary image encoding, the Item:Length
//	values of the preceding secondary media item resources, and all
//	preceding Item:Padding values.
//
// The first item must be the Primary one, and every later item must have
// an Item:Length. A GainMap item must be a JPEG of a length greater than
// 0, since a length of 0 shares the resource of the item before it, and
// must lie within the file.
func (p *xmpPacket) gainMapSpan(primarySize, n int) (span, bool, error) {
	if !p.hasDirectory {
		return span{}, false, nil
	}
	if len(p.items) == 0 || p.items[0].fields["Semantic"] != semanticPrimary {
		return span{}, false, FormatError(`the first Container:Item is not the "Primary" one`)
	}
	off := int64(primarySize)
	var found span
	ok := false
	for k, it := range p.items {
		semantic := it.fields["Semantic"]
		if k > 0 {
			if semantic == semanticPrimary {
				return span{}, false, FormatError(`more than one "Primary" Container:Item`)
			}
			length, err := it.integer("Length", true)
			if err != nil {
				return span{}, false, err
			}
			if semantic == semanticGainMap {
				if ok {
					return span{}, false, FormatError(`more than one "GainMap" Container:Item`)
				}
				if mime := it.fields["Mime"]; mime != mimeJPEG {
					return span{}, false, UnsupportedError(fmt.Sprintf("gain map of MIME type %q", mime))
				}
				if length == 0 || off+length > int64(n) {
					return span{}, false, FormatError(fmt.Sprintf("GainMap item of %d bytes at offset %d is not within the file", length, off))
				}
				found, ok = span{off: int(off), size: int(length)}, true
			}
			off += length
		}
		padding, err := it.integer("Padding", false)
		if err != nil {
			return span{}, false, err
		}
		off += padding
		if off > int64(n) {
			// Every later item would start past the end of the file.
			if !ok {
				return span{}, false, FormatError("Container:Directory describes more bytes than the file holds")
			}
			break
		}
	}
	return found, ok, nil
}

// integer returns the Item field name as a non-negative integer, 0 when it
// is absent and not required.
func (it *mediaItem) integer(name string, required bool) (int64, error) {
	s, ok := it.fields[name]
	if !ok {
		if required {
			return 0, FormatError(fmt.Sprintf("secondary Container:Item has no Item:%s", name))
		}
		return 0, nil
	}
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || v < 0 || v > 1<<40 {
		return 0, FormatError(fmt.Sprintf("Item:%s %q is not a valid length", name, s))
	}
	return v, nil
}

// metadata reads the hdrgm metadata of a gain map image's XMP packet, Ultra
// HDR v1.1, "HDR Gain map metadata": Version, GainMapMax and
// HDRCapacityMax are required, and the other fields take their defaults
// when absent. GainMapMin, GainMapMax, Gamma, OffsetSDR and OffsetHDR are
// a single Real or an ordered array of one or three. A Version other than
// "1.0" returns an UnsupportedError, and BaseRenditionIsHDR "True" a
// FormatError, since the table says that it "Must be "False"". The values
// are then checked by gainmap.Metadata.Validate; "Handle invalid metadata"
// makes any failure a reason to ignore the gain map.
func (p *xmpPacket) metadata() (gainmap.Metadata, error) {
	var md gainmap.Metadata
	version, ok := p.version()
	if !ok {
		return md, FormatError("gain map XMP has no hdrgm:Version")
	}
	if version != "1.0" {
		return md, UnsupportedError(fmt.Sprintf("hdrgm:Version %q", version))
	}
	md = gainmap.Uniform(0)
	for _, f := range []struct {
		name     string
		dst      *[3]float64
		required bool
	}{
		{"GainMapMin", &md.GainMapMin, false},
		{"GainMapMax", &md.GainMapMax, true},
		{"Gamma", &md.Gamma, false},
		{"OffsetSDR", &md.OffsetSDR, false},
		{"OffsetHDR", &md.OffsetHDR, false},
	} {
		v, ok := p.props[f.name]
		if !ok {
			if f.required {
				return md, FormatError("gain map XMP has no hdrgm:" + f.name)
			}
			continue
		}
		if len(v) != 1 && len(v) != 3 {
			return md, FormatError(fmt.Sprintf("hdrgm:%s has %d values, not 1 or 3", f.name, len(v)))
		}
		for c := range 3 {
			r, err := real(f.name, v[min(c, len(v)-1)])
			if err != nil {
				return md, err
			}
			f.dst[c] = r
		}
	}
	for _, f := range []struct {
		name     string
		dst      *float64
		required bool
	}{
		{"HDRCapacityMin", &md.HDRCapacityMin, false},
		{"HDRCapacityMax", &md.HDRCapacityMax, true},
	} {
		v, ok := p.props[f.name]
		if !ok {
			if f.required {
				return md, FormatError("gain map XMP has no hdrgm:" + f.name)
			}
			continue
		}
		if len(v) != 1 {
			return md, FormatError(fmt.Sprintf("hdrgm:%s has %d values, not 1", f.name, len(v)))
		}
		r, err := real(f.name, v[0])
		if err != nil {
			return md, err
		}
		*f.dst = r
	}
	if v, ok := p.props["BaseRenditionIsHDR"]; ok {
		if len(v) != 1 {
			return md, FormatError("hdrgm:BaseRenditionIsHDR is not a single Boolean")
		}
		switch strings.TrimSpace(v[0]) {
		case "False":
		case "True":
			return md, FormatError(`hdrgm:BaseRenditionIsHDR is "True"`)
		default:
			return md, FormatError(fmt.Sprintf("hdrgm:BaseRenditionIsHDR %q is not a Boolean", v[0]))
		}
	}
	if err := md.Validate(); err != nil {
		return md, err
	}
	return md, nil
}

// real parses an XMP Real.
func real(name, s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, FormatError(fmt.Sprintf("hdrgm:%s %q is not a Real", name, s))
	}
	return v, nil
}

// primaryXMP returns the XMP packet of the primary image: hdrgm:Version,
// which Ultra HDR v1.1, "Signal of the format", requires, and the
// Container:Directory of "Container element" and "Item element", with the
// Primary item first and a GainMap item of gainMapLength bytes, laid out
// as the specification's "Example GContainer XMP" and libultrahdr
// (generateXmpForPrimaryImage in jpegrutils.cpp) write it. The gain map
// follows the primary image with no padding.
//
// The properties of extra, the caller's XMP, unless it is nil, are
// written in the same rdf:Description element, after hdrgm:Version and
// after the directory, as appendRDF writes them, so that the primary
// image has one XMP packet. The element then describes extra.about, the
// resource that the properties describe, which is the empty string of the
// specification's example in most packets.
//
// primaryXMP returns false instead when the packet would be longer than
// limit bytes, which appendRDF stops writing the properties at, so that
// merging them takes memory in proportion to limit rather than to how
// long the packet would be.
func primaryXMP(gainMapLength int64, extra *rdfPacket, limit int) ([]byte, bool) {
	w := newRDFPrefixes(map[string]string{"x": nsX, "rdf": nsRDF, "hdrgm": nsHDRGM, "Container": nsContainer, "Item": nsItem})
	var about string
	var attrs, elems []byte
	if extra != nil {
		about = extra.about
		var ok bool
		if attrs, elems, ok = extra.appendRDF(w, "   ", limit); !ok {
			return nil, false
		}
	}
	b := fmt.Appendf(nil, `<x:xmpmeta xmlns:x="%s">
 <rdf:RDF xmlns:rdf="%s">
  <rdf:Description rdf:about="%s" xmlns:hdrgm="%s" xmlns:Container="%s" xmlns:Item="%s"%s hdrgm:Version="1.0"%s>
   <Container:Directory>
    <rdf:Seq>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="%s" Item:Mime="%s"/>
     </rdf:li>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="%s" Item:Mime="%s" Item:Length="%d"/>
     </rdf:li>
    </rdf:Seq>
   </Container:Directory>
%s  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`, nsX, nsRDF, attrEscaper.Replace(about), nsHDRGM, nsContainer, nsItem, w.decls, attrs,
		semanticPrimary, mimeJPEG, semanticGainMap, mimeJPEG, gainMapLength, elems)
	return b, len(b) <= limit
}

// gainMapXMP returns the XMP packet of the gain map image with the hdrgm
// metadata md, Ultra HDR v1.1, "HDR Gain map metadata": every field, with
// hdrgm:BaseRenditionIsHDR "False". A field with the same value in every
// channel is a single Real in an attribute, as the tip under that heading
// asks for "whenever possible", and one that differs is an element
// holding an rdf:Seq of the three, "an ordered array of Reals". Each Real
// is written in decimal, without an exponent, with the fewest digits that
// read back as the same float64.
func gainMapXMP(md *gainmap.Metadata) []byte {
	real := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	var attrs, elems strings.Builder
	for _, p := range []struct {
		name string
		v    [3]float64
	}{
		{"GainMapMin", md.GainMapMin},
		{"GainMapMax", md.GainMapMax},
		{"Gamma", md.Gamma},
		{"OffsetSDR", md.OffsetSDR},
		{"OffsetHDR", md.OffsetHDR},
	} {
		if p.v[0] == p.v[1] && p.v[0] == p.v[2] {
			fmt.Fprintf(&attrs, "\n   hdrgm:%s=\"%s\"", p.name, real(p.v[0]))
			continue
		}
		fmt.Fprintf(&elems, "   <hdrgm:%s>\n    <rdf:Seq>\n", p.name)
		for _, v := range p.v {
			fmt.Fprintf(&elems, "     <rdf:li>%s</rdf:li>\n", real(v))
		}
		fmt.Fprintf(&elems, "    </rdf:Seq>\n   </hdrgm:%s>\n", p.name)
	}
	fmt.Fprintf(&attrs, "\n   hdrgm:HDRCapacityMin=\"%s\"\n   hdrgm:HDRCapacityMax=\"%s\"\n   hdrgm:BaseRenditionIsHDR=\"False\"",
		real(md.HDRCapacityMin), real(md.HDRCapacityMax))
	return fmt.Appendf(nil, `<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="%s">
  <rdf:Description rdf:about="" xmlns:hdrgm="%s"
   hdrgm:Version="1.0"%s>
%s  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`, nsRDF, nsHDRGM, attrs.String(), elems.String())
}

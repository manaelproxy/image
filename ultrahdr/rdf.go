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
	"slices"
	"strconv"
	"strings"
)

// The namespace of x:xmpmeta, the element that wraps an XMP packet's
// rdf:RDF, and those that Namespaces in XML 1.0, Section 3, binds to the
// prefixes xml and xmlns.
const (
	nsX     = "adobe:ns:meta/"
	nsXML   = "http://www.w3.org/XML/1998/namespace"
	nsXMLNS = "http://www.w3.org/2000/xmlns/"
)

// utf8BOM is the byte order mark in UTF-8, which may start a packet.
const utf8BOM = "\xef\xbb\xbf"

var (
	rdfRDF   = xml.Name{Space: nsRDF, Local: "RDF"}
	xmpMeta  = xml.Name{Space: nsX, Local: "xmpmeta"}
	xapMeta  = xml.Name{Space: nsX, Local: "xapmeta"}
	rdfAbout = xml.Name{Space: nsRDF, Local: "about"}
	rdfType  = xml.Name{Space: nsRDF, Local: "type"}
	xmlLang  = xml.Name{Space: nsXML, Local: "lang"}
	xmlBase  = xml.Name{Space: nsXML, Local: "base"}
)

// rdfPacket holds the properties of an XMP packet, as parseRDF reads them
// and appendRDF writes them into another packet.
type rdfPacket struct {
	// about is the rdf:about of the packet's rdf:Description elements,
	// which all describe the same resource, so that their properties are
	// those of one.
	about string
	// props are the properties of those elements in the order they
	// appear, the attributes of each element before its elements.
	props []rdfProperty
	// prefixes holds the prefix that the packet first declares for each
	// namespace, which appendRDF keeps where it can.
	prefixes map[string]string
}

// rdfProperty is a property of an rdf:Description element: a property
// attribute or a property element, RDF 1.1 XML Syntax, Sections 7.2.11
// (nodeElement) and 7.2.14 (propertyElt).
type rdfProperty struct {
	name xml.Name
	// value is the value of a property attribute.
	value string
	// tokens are those of a property element, from its start element to
	// its end element, with their names in their namespaces and without
	// namespace declarations, or nil for a property attribute.
	tokens []xml.Token
	// lang is the xml:lang in scope on the rdf:Description element, which
	// applies to the property unless a property element sets its own.
	lang string
}

// parseRDF reads the properties of an XMP packet, serialized as RDF/XML
// (RDF 1.1 XML Syntax) in the form that XMP packets take, the form of the
// Ultra HDR specification's "Example GContainer XMP" too: an rdf:RDF
// element, at the root or inside an x:xmpmeta or x:xapmeta one, that
// holds rdf:Description elements, whose attributes and child elements
// are the properties. A property element is kept whole, as the tokens
// that encoding/xml reads from it. An x:xmpmeta element
// without rdf:RDF holds no property. Processing instructions, such as the
// xpacket wrapper, comments and a document type declaration before the
// root element are skipped.
//
// It returns a FormatError for a packet that is not well-formed XML with
// namespaces, Namespaces in XML 1.0, or not RDF/XML of that form: a root element of another
// kind, a markup declaration after it starts, a node element other than
// rdf:Description, an rdf:Description
// with rdf:ID or rdf:nodeID, with an rdf:about that differs from another
// one's or with xml:base, a property without a namespace or in that of
// RDF, but rdf:type, which RDF/XML keeps for its syntax, and a property
// given twice. Those would change what the properties say once they are
// written into another packet.
//
// encoding/xml reads no DTD and expands no entities beyond the five
// predefined ones, so the work parseRDF does is in proportion to the size
// of the packet. What it keeps is bounded by limit too: it also returns a
// FormatError once the properties it has read could not be written in
// limit bytes, counting for each the fewest bytes that appendRDF writes it
// in, with its names, its values and the xml:lang it is written with, so
// that a packet whose properties no APP1 segment holds once written is not
// kept whole, and for a start or end tag longer than limit bytes, which it
// stops reading there, since encoding/xml reads a start tag whole with
// several times its length in attributes.
func parseRDF(b []byte, limit int) (*rdfPacket, error) {
	p := &rdfPacket{prefixes: map[string]string{}}
	type role uint8
	const (
		roleWrapper role = iota + 1
		roleRDF
		roleDescription
		roleProperty
	)
	type frame struct {
		raw   xml.Name // as written, which the end element repeats
		name  xml.Name // in its namespace
		role  role
		bound []string // the prefixes it declares, "" for the default
		lang  string
	}
	var (
		stack   []frame
		rooted  bool
		aboutOK bool
		prop    *rdfProperty
		// The depth of the property element that prop is.
		propDepth int
		seen      = map[xml.Name]bool{}
		// size is the fewest bytes that appendRDF writes the properties
		// read so far in.
		size int
	)
	// grow adds n bytes to size, failing once it is more than limit.
	grow := func(n int) error {
		if n > limit-size {
			return FormatError(fmt.Sprintf("XMP packet has properties that take more than %d bytes once written", limit))
		}
		size += n
		return nil
	}
	// qlen returns the fewest bytes that appendRDF writes the name n in:
	// its local name, after a prefix of one byte if it has a namespace.
	qlen := func(n xml.Name) int {
		if n.Space == "" {
			return len(n.Local)
		}
		return len("p:") + len(n.Local)
	}
	// written returns the fewest bytes that appendRDF writes an attribute
	// in, ` name="value"`.
	written := func(n xml.Name, value string) int { return len(` =""`) + qlen(n) + len(value) }
	// bindings holds the namespaces that each prefix is bound to by the
	// elements of the stack, the innermost last.
	bindings := map[string][]string{}
	lookup := func(prefix string) (string, bool) {
		if b := bindings[prefix]; len(b) > 0 {
			return b[len(b)-1], true
		}
		return "", prefix == ""
	}
	bind := func(f *frame, prefix, uri string) {
		f.bound = append(f.bound, prefix)
		bindings[prefix] = append(bindings[prefix], uri)
	}
	resolve := func(n xml.Name, attr bool) (xml.Name, error) {
		if !isNCName(n.Local) || (n.Space != "" && !isNCName(n.Space)) {
			return n, FormatError(fmt.Sprintf("XMP packet has the name %q, which is not a qualified name", n.Space+":"+n.Local))
		}
		switch {
		case n.Space == "xml":
			n.Space = nsXML
		case n.Space == "" && attr:
		default:
			uri, ok := lookup(n.Space)
			if !ok {
				return n, FormatError(fmt.Sprintf("XMP packet uses the undeclared prefix %q", n.Space))
			}
			n.Space = uri
		}
		return n, nil
	}
	add := func(pr rdfProperty) error {
		if seen[pr.name] {
			return FormatError(fmt.Sprintf("XMP property {%s}%s appears twice", pr.name.Space, pr.name.Local))
		}
		seen[pr.name] = true
		p.props = append(p.props, pr)
		return nil
	}
	in := &tagReader{b: bytes.TrimPrefix(b, []byte(utf8BOM))}
	d := xml.NewDecoder(in)
	for {
		// A tag is read no further than limit bytes from its start.
		in.end = len(in.b)
		if off := int(d.InputOffset()); off+1 < len(in.b) && in.b[off] == '<' && in.b[off+1] != '!' && in.b[off+1] != '?' && limit < len(in.b)-off {
			in.end = off + limit
		}
		tok, err := d.RawToken()
		if in.cut {
			return nil, FormatError(fmt.Sprintf("XMP packet has a tag longer than %d bytes", limit))
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, FormatError("XMP packet: " + err.Error())
		}
		switch t := tok.(type) {
		case xml.StartElement:
			f := frame{raw: t.Name}
			if len(stack) > 0 {
				f.lang = stack[len(stack)-1].lang
			}
			// Namespace declarations, Namespaces in XML 1.0, Section 3.
			var attrs []xml.Attr
			for _, a := range t.Attr {
				switch {
				case a.Name.Space == "xmlns":
					if a.Value == "" || !isNCName(a.Name.Local) || a.Name.Local == "xmlns" || a.Value == nsXMLNS ||
						(a.Name.Local == "xml") != (a.Value == nsXML) {
						return nil, FormatError(fmt.Sprintf("XMP packet binds the prefix %q to %q", a.Name.Local, a.Value))
					}
					bind(&f, a.Name.Local, a.Value)
					if _, ok := p.prefixes[a.Value]; !ok {
						p.prefixes[a.Value] = a.Name.Local
					}
				case a.Name.Space == "" && a.Name.Local == "xmlns":
					if a.Value == nsXML || a.Value == nsXMLNS {
						return nil, FormatError(fmt.Sprintf("XMP packet binds the default namespace to %q", a.Value))
					}
					bind(&f, "", a.Value)
				default:
					attrs = append(attrs, a)
				}
			}
			stack = append(stack, f)
			name, err := resolve(t.Name, false)
			if err != nil {
				return nil, err
			}
			names := map[xml.Name]bool{}
			for i := range attrs {
				if attrs[i].Name, err = resolve(attrs[i].Name, true); err != nil {
					return nil, err
				}
				if names[attrs[i].Name] {
					return nil, FormatError(fmt.Sprintf("XMP packet has the attribute %s twice in an element", attrs[i].Name.Local))
				}
				names[attrs[i].Name] = true
				if attrs[i].Name == xmlLang {
					stack[len(stack)-1].lang = attrs[i].Value
				}
			}
			top := &stack[len(stack)-1]
			top.name = name
			var parent role
			if len(stack) > 1 {
				parent = stack[len(stack)-2].role
			}
			switch {
			case parent == roleProperty || parent == roleDescription:
				// appendTokens writes the element as `<name/>` at the
				// fewest, with its attributes, and with the xml:lang of
				// the property on its first element unless it has its
				// own.
				n := len("</>") + qlen(name)
				if parent == roleDescription {
					if name.Space == "" || (name.Space == nsRDF && name != rdfType) {
						return nil, FormatError(fmt.Sprintf("rdf:Description has the element {%s}%s, which is not a property", name.Space, name.Local))
					}
					prop = &rdfProperty{name: name, lang: stack[len(stack)-2].lang}
					propDepth = len(stack)
					if !names[xmlLang] {
						n += len(prop.lang)
					}
				}
				for _, a := range attrs {
					n += written(a.Name, a.Value)
				}
				if err := grow(n); err != nil {
					return nil, err
				}
				top.role = roleProperty
				prop.tokens = append(prop.tokens, xml.StartElement{Name: name, Attr: attrs})
				continue
			case len(stack) == 1:
				if rooted {
					return nil, FormatError("XMP packet has more than one root element")
				}
				rooted = true
				switch name {
				case xmpMeta, xapMeta:
					top.role = roleWrapper
				case rdfRDF:
					top.role = roleRDF
				default:
					return nil, FormatError(fmt.Sprintf("XMP packet has the root element {%s}%s, not x:xmpmeta or rdf:RDF", name.Space, name.Local))
				}
			case parent == roleWrapper && name == rdfRDF:
				top.role = roleRDF
			case parent == roleRDF && name == rdfDescription:
				top.role = roleDescription
			default:
				return nil, FormatError(fmt.Sprintf("XMP packet has the element {%s}%s where RDF/XML has rdf:RDF or rdf:Description", name.Space, name.Local))
			}
			about := ""
			for _, a := range attrs {
				if a.Name == xmlBase {
					return nil, FormatError("XMP packet has xml:base outside its properties")
				}
				if top.role != roleDescription {
					continue
				}
				switch {
				case a.Name == rdfAbout:
					about = a.Value
				case a.Name.Space == nsXML:
				case a.Name.Space == "" || (a.Name.Space == nsRDF && a.Name != rdfType):
					return nil, FormatError(fmt.Sprintf("rdf:Description has the attribute {%s}%s, which is not a property", a.Name.Space, a.Name.Local))
				default:
					// appendRDF writes a property attribute in the scope
					// of an xml:lang as an element with it.
					n := written(a.Name, a.Value)
					if a.Name != rdfType {
						n += len(top.lang)
					}
					if err := grow(n); err != nil {
						return nil, err
					}
					if err := add(rdfProperty{name: a.Name, value: a.Value, lang: top.lang}); err != nil {
						return nil, err
					}
				}
			}
			if top.role == roleDescription {
				if aboutOK && about != p.about {
					return nil, FormatError(fmt.Sprintf("rdf:Description elements describe %q and %q", p.about, about))
				}
				p.about, aboutOK = about, true
			}
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].raw != t.Name {
				return nil, FormatError(fmt.Sprintf("XMP packet has an unexpected end element %s", t.Name.Local))
			}
			f := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, prefix := range f.bound {
				bindings[prefix] = bindings[prefix][:len(bindings[prefix])-1]
			}
			if f.role != roleProperty {
				continue
			}
			prop.tokens = append(prop.tokens, xml.EndElement{Name: f.name})
			if len(stack) < propDepth {
				if err := add(*prop); err != nil {
					return nil, err
				}
				prop = nil
			}
		case xml.Directive:
			// XML 1.0, Section 2.8, has the document type declaration
			// before the root element, and Section 3.1 no markup
			// declaration in its content, which encoding/xml reads too.
			if rooted {
				return nil, FormatError("XMP packet has a markup declaration after its root element starts")
			}
		case xml.CharData:
			if prop != nil {
				if err := grow(len(t)); err != nil {
					return nil, err
				}
				prop.tokens = append(prop.tokens, t.Copy())
			} else if len(bytes.Trim(t, " \t\r\n")) != 0 {
				return nil, FormatError("XMP packet has text outside its properties")
			}
		}
	}
	if len(stack) != 0 {
		return nil, FormatError("XMP packet ends inside an element")
	}
	if !rooted {
		return nil, FormatError("XMP packet has no root element")
	}
	return p, nil
}

// tagReader reads b to encoding/xml, which reads a start element whole,
// with all its attributes, before returning it: it ends at end instead,
// reporting cut, so that parseRDF can stop a tag that takes longer than
// its limit. encoding/xml allocates for each attribute several times the
// bytes it takes, so that a tag of many is what reading a packet takes
// most memory for. Comments, processing instructions and text, which it
// keeps as the bytes they are, are read to the end of b.
type tagReader struct {
	b   []byte
	pos int
	end int
	cut bool
}

func (r *tagReader) ReadByte() (byte, error) {
	if r.pos >= r.end {
		r.cut = r.end < len(r.b)
		return 0, io.EOF
	}
	r.pos++
	return r.b[r.pos-1], nil
}

func (r *tagReader) Read(p []byte) (int, error) {
	if r.pos >= r.end {
		r.cut = r.end < len(r.b)
		return 0, io.EOF
	}
	n := copy(p, r.b[r.pos:r.end])
	r.pos += n
	return n, nil
}

// rdfPrefixes assigns the prefixes of the namespaces that appendRDF
// writes into a packet, keeping those that the packet declares itself.
type rdfPrefixes struct {
	byURI map[string]string
	taken map[string]bool
	// decls declares each namespace that assign gave a prefix, in the
	// order it gave them, for the element that holds the properties.
	decls []byte
}

// newRDFPrefixes returns the prefixes of a packet that binds those of
// fixed, from prefix to namespace, itself, besides xml and xmlns.
func newRDFPrefixes(fixed map[string]string) *rdfPrefixes {
	w := &rdfPrefixes{
		byURI: map[string]string{nsXML: "xml"},
		taken: map[string]bool{"xml": true, "xmlns": true},
	}
	for prefix, uri := range fixed {
		w.byURI[uri], w.taken[prefix] = prefix, true
	}
	return w
}

// assign gives each namespace of uris that has none a prefix and
// declares it: the one that preferred holds for it if that is free, and
// otherwise one generated, once every preferred prefix that is free has
// been given, so that a generated one does not take it. Names without a
// namespace keep none. It stops, and reports false, before a declaration
// would make the declarations longer than limit bytes, judged by the
// prefix and the namespace unescaped, which escaping only lengthens.
func (w *rdfPrefixes) assign(uris []string, preferred map[string]string, limit int) bool {
	var rest []string
	for _, uri := range uris {
		if _, ok := w.byURI[uri]; ok || uri == "" {
			continue
		}
		prefix := preferred[uri]
		// Namespaces in XML 1.0, Section 3, reserves the prefixes that
		// start with xml, in any case. A prefix that is not plain ASCII is
		// replaced too, since it starts the name it is written in, which
		// encoding/xml checks with the name characters of XML 1.0, Fourth
		// Edition, whereas the prefix may be one of Fifth Edition's.
		if !isASCIIName(prefix) || w.taken[prefix] || strings.HasPrefix(strings.ToLower(prefix), "xml") {
			rest = append(rest, uri)
			continue
		}
		if !w.bind(prefix, uri, limit) {
			return false
		}
	}
	k := 0
	for _, uri := range rest {
		if _, ok := w.byURI[uri]; ok {
			continue
		}
		for {
			k++
			if prefix := "ns" + strconv.Itoa(k); !w.taken[prefix] {
				if !w.bind(prefix, uri, limit) {
					return false
				}
				break
			}
		}
	}
	return true
}

// bind gives the namespace uri the prefix and declares it, unless the
// declaration would make w.decls longer than limit bytes.
func (w *rdfPrefixes) bind(prefix, uri string, limit int) bool {
	if len(prefix)+len(uri) > limit-len(w.decls)-len(` xmlns:=""`) {
		return false
	}
	w.byURI[uri], w.taken[prefix] = prefix, true
	w.decls = fmt.Appendf(w.decls, ` xmlns:%s="%s"`, prefix, attrEscaper.Replace(uri))
	return true
}

// qname returns the qualified name of n under the prefixes assigned.
func (w *rdfPrefixes) qname(n xml.Name) string {
	if n.Space == "" {
		return n.Local
	}
	return w.byURI[n.Space] + ":" + n.Local
}

// The escaping of character data and of attribute values. Carriage
// returns, and the white space of attribute values, are written as
// character references so that they are read back as they are, rather
// than normalized, XML 1.0, Sections 2.11 and 3.3.3.
var (
	textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", "&#xD;")
	attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;",
		"\t", "&#x9;", "\n", "&#xA;", "\r", "&#xD;")
)

// appendRDF writes the properties of p for an rdf:Description element of
// another packet, whose prefixes w holds: it gives a prefix to each
// namespace that they use, and returns the property attributes, each
// after a space, and the property elements, each on a line of its own
// after indent. A property that has an xml:lang in scope is written with
// it, so that it keeps its language in the element it is written into: a
// property attribute as the property element that RDF 1.1 XML Syntax,
// Section 7.2.25, makes it equal to, with the xml:lang. An rdf:type
// attribute stays one, since its value is an IRI, not a literal that a
// language applies to (Section 7.2.11).
//
// Since every property in the scope of an xml:lang is written with it,
// and every name with the prefix that its namespace is given, which may be
// a long one that the packet declares once, a packet can be written much
// longer than it is. appendRDF therefore stops, and reports false, once
// the declarations of w, attrs and elems hold more than limit bytes,
// checking it after each name or value that it writes, so that it writes
// at most limit bytes and one name or value more. parseRDF, given the
// same limit, keeps no name or value longer than that.
func (p *rdfPacket) appendRDF(w *rdfPrefixes, indent string, limit int) (attrs, elems []byte, ok bool) {
	if !w.assign(p.namespaces(), p.prefixes, limit) {
		return nil, nil, false
	}
	for _, pr := range p.props {
		if len(w.decls)+len(attrs)+len(elems) > limit {
			return nil, nil, false
		}
		switch {
		case pr.tokens == nil && (pr.lang == "" || pr.name == rdfType):
			attrs = fmt.Appendf(attrs, ` %s="%s"`, w.qname(pr.name), attrEscaper.Replace(pr.value))
		case pr.tokens == nil:
			q := w.qname(pr.name)
			elems = fmt.Appendf(elems, "%s<%s xml:lang=\"%s\">%s</%s>\n",
				indent, q, attrEscaper.Replace(pr.lang), textEscaper.Replace(pr.value), q)
		default:
			elems = append(elems, indent...)
			if elems, ok = w.appendTokens(elems, pr.tokens, pr.lang, limit-len(w.decls)-len(attrs)); !ok {
				return nil, nil, false
			}
			elems = append(elems, '\n')
		}
	}
	if len(w.decls)+len(attrs)+len(elems) > limit {
		return nil, nil, false
	}
	return attrs, elems, true
}

// packet returns the properties of p as an XMP packet of their own, in
// one rdf:Description element of p.about, as primaryXMP lays out the
// packet of the primary image, or false when it would be longer than
// limit bytes.
func (p *rdfPacket) packet(limit int) ([]byte, bool) {
	w := newRDFPrefixes(map[string]string{"x": nsX, "rdf": nsRDF})
	attrs, elems, ok := p.appendRDF(w, "   ", limit)
	if !ok {
		return nil, false
	}
	b := fmt.Appendf(nil, `<x:xmpmeta xmlns:x="%s">
 <rdf:RDF xmlns:rdf="%s">
  <rdf:Description rdf:about="%s"%s%s>
%s  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`, nsX, nsRDF, attrEscaper.Replace(p.about), w.decls, attrs, elems)
	return b, len(b) <= limit
}

// appendTokens writes the tokens of a property element, adding lang as
// the xml:lang of the element when it is not empty and the element has
// none of its own. An element without content is written as an empty
// element tag. It stops, and reports false, once b holds more than limit
// bytes.
func (w *rdfPrefixes) appendTokens(b []byte, tokens []xml.Token, lang string, limit int) ([]byte, bool) {
	for i := 0; i < len(tokens); i++ {
		if len(b) > limit {
			return b, false
		}
		switch t := tokens[i].(type) {
		case xml.StartElement:
			b = append(b, '<')
			b = append(b, w.qname(t.Name)...)
			hasLang := false
			for _, a := range t.Attr {
				if len(b) > limit {
					return b, false
				}
				hasLang = hasLang || a.Name == xmlLang
				b = fmt.Appendf(b, ` %s="%s"`, w.qname(a.Name), attrEscaper.Replace(a.Value))
			}
			if i == 0 && lang != "" && !hasLang {
				b = fmt.Appendf(b, ` xml:lang="%s"`, attrEscaper.Replace(lang))
			}
			if i+1 < len(tokens) {
				if _, ok := tokens[i+1].(xml.EndElement); ok {
					b = append(b, "/>"...)
					i++
					continue
				}
			}
			b = append(b, '>')
		case xml.EndElement:
			b = fmt.Appendf(b, "</%s>", w.qname(t.Name))
		case xml.CharData:
			b = append(b, textEscaper.Replace(string(t))...)
		}
	}
	return b, len(b) <= limit
}

// namespaces returns the namespaces of the names of the properties of p,
// and of the elements and attributes of its property elements, in the
// order they first appear.
func (p *rdfPacket) namespaces() []string {
	var uris []string
	seen := map[string]bool{}
	for _, pr := range p.props {
		pr.eachNamespace(func(uri string) {
			if !seen[uri] {
				seen[uri] = true
				uris = append(uris, uri)
			}
		})
	}
	return uris
}

// uses reports whether the name of pr, or of an element or attribute of a
// property element, is in one of the namespaces uris.
func (pr *rdfProperty) uses(uris ...string) bool {
	found := false
	pr.eachNamespace(func(uri string) { found = found || slices.Contains(uris, uri) })
	return found
}

// eachNamespace calls f with the namespace of the name of pr and, for a
// property element, with that of each of its elements and attributes.
func (pr *rdfProperty) eachNamespace(f func(string)) {
	f(pr.name.Space)
	for _, tok := range pr.tokens {
		if s, ok := tok.(xml.StartElement); ok {
			f(s.Name.Space)
			for _, a := range s.Attr {
				f(a.Name.Space)
			}
		}
	}
}

// isNCName reports whether s is an NCName, Namespaces in XML 1.0, Section
// 3: a name of XML 1.0, Section 2.3, productions [4] and [4a], without a
// colon. encoding/xml checks the names it reads, with the colon, but not
// their parts.
func isNCName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' ||
			r >= 0xc0 && r <= 0xd6 || r >= 0xd8 && r <= 0xf6 || r >= 0xf8 && r <= 0x2ff ||
			r >= 0x370 && r <= 0x37d || r >= 0x37f && r <= 0x1fff || r >= 0x200c && r <= 0x200d ||
			r >= 0x2070 && r <= 0x218f || r >= 0x2c00 && r <= 0x2fef || r >= 0x3001 && r <= 0xd7ff ||
			r >= 0xf900 && r <= 0xfdcf || r >= 0xfdf0 && r <= 0xfffd || r >= 0x10000 && r <= 0xeffff:
		case i > 0 && (r == '-' || r == '.' || r >= '0' && r <= '9' || r == 0xb7 ||
			r >= 0x300 && r <= 0x36f || r >= 0x203f && r <= 0x2040):
		default:
			return false
		}
	}
	return true
}

// isASCIIName reports whether s is an NCName of ASCII letters, digits,
// '_', '-' and '.', which starts with a letter or '_'.
func isASCIIName(s string) bool {
	for i := range len(s) {
		c := s[i]
		letter := c == '_' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
		if !letter && (i == 0 || c != '-' && c != '.' && (c < '0' || c > '9')) {
			return false
		}
	}
	return s != ""
}

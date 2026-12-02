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
	"math"
	"slices"
	"strings"
	"testing"
)

// testXMP is an XMP packet as photo tools write it: in an xpacket wrapper,
// with two rdf:Description elements of their own prefixes, simple values
// in attributes and elements, a language alternative, an ordered array, a
// structure, a resource, an xml:lang in scope on a description, values
// that need escaping, a default namespace, and prefixes that the
// container's packet binds to its own namespaces or that a generated
// prefix would take.
const testXMP = "\xef\xbb\xbf" + `<?xpacket begin="` + "\xef\xbb\xbf" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/" x:xmptk="test">
 <!-- a comment -->
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about=""
    xmlns:xmp="http://ns.adobe.com/xap/1.0/"
    xmlns:Container="http://purl.org/dc/elements/1.1/"
    xmp:CreatorTool="tool &amp; &lt;version&gt; &quot;1&quot;&#x9;&#xA;&#xD;"
    xmp:Rating="5">
   <Container:title>
    <rdf:Alt>
     <rdf:li xml:lang="x-default">A title</rdf:li>
     <rdf:li xml:lang="ja">題名</rdf:li>
    </rdf:Alt>
   </Container:title>
   <Container:creator>
    <rdf:Seq>
     <rdf:li>One</rdf:li>
     <rdf:li>Two &amp; three&#xD;</rdf:li>
    </rdf:Seq>
   </Container:creator>
  </rdf:Description>
  <rdf:Description rdf:about="" xml:lang="en"
    xmlns:hdrgm="http://ns.example.com/not-hdrgm/"
    xmlns:ns1="http://ns.example.com/ns1/"
    hdrgm:Caption="in English">
   <hdrgm:Flash rdf:parseType="Resource">
    <ns1:Fired>True</ns1:Fired>
    <ns1:Mode/>
   </hdrgm:Flash>
   <ns1:Note xml:lang="fr">en français</ns1:Note>
   <Licence xmlns="http://ns.example.com/default/" rdf:resource="https://example.com/licence"/>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`

// canonicalRDF returns the properties of p, but those in skip's
// namespaces, in a form that is the same for every serialization that
// says the same: each property as the element that it is or that
// RDF/XML makes it equal to, with its names in their namespaces, its
// attributes sorted, and the xml:lang that applies to it, sorted, since
// the order of the properties of a resource says nothing. An rdf:type
// attribute is the element with rdf:resource, without a language, that
// RDF 1.1 XML Syntax, Section 7.2.11, makes it equal to.
func canonicalRDF(p *rdfPacket, skip ...string) []string {
	var out []string
	for _, pr := range p.props {
		if slices.Contains(skip, pr.name.Space) {
			continue
		}
		tokens := pr.tokens
		lang := pr.lang
		switch {
		case tokens == nil && pr.name == rdfType:
			resource := xml.Attr{Name: xml.Name{Space: nsRDF, Local: "resource"}, Value: pr.value}
			tokens = []xml.Token{xml.StartElement{Name: pr.name, Attr: []xml.Attr{resource}}, xml.EndElement{Name: pr.name}}
			lang = ""
		case tokens == nil:
			tokens = []xml.Token{xml.StartElement{Name: pr.name}, xml.CharData(pr.value), xml.EndElement{Name: pr.name}}
		}
		var b strings.Builder
		for i := 0; i < len(tokens); i++ {
			switch t := tokens[i].(type) {
			case xml.StartElement:
				var attrs []string
				for _, a := range t.Attr {
					if i == 0 && a.Name == xmlLang {
						lang = a.Value
						continue
					}
					attrs = append(attrs, fmt.Sprintf("{%s}%s=%q", a.Name.Space, a.Name.Local, a.Value))
				}
				slices.Sort(attrs)
				fmt.Fprintf(&b, "<{%s}%s %s>", t.Name.Space, t.Name.Local, strings.Join(attrs, " "))
			case xml.EndElement:
				fmt.Fprintf(&b, "</{%s}%s>", t.Name.Space, t.Name.Local)
			case xml.CharData:
				// Text that a skipped comment divides is joined.
				text := string(t)
				for i+1 < len(tokens) {
					next, ok := tokens[i+1].(xml.CharData)
					if !ok {
						break
					}
					text += string(next)
					i++
				}
				if text != "" {
					fmt.Fprintf(&b, "%q", text)
				}
			}
		}
		out = append(out, fmt.Sprintf("lang=%q %s", lang, b.String()))
	}
	slices.Sort(out)
	return out
}

func TestParseRDF(t *testing.T) {
	p, err := parseRDF([]byte(testXMP), math.MaxInt)
	if err != nil {
		t.Fatal(err)
	}
	const (
		dc  = "http://purl.org/dc/elements/1.1/"
		xmp = "http://ns.adobe.com/xap/1.0/"
		ex  = "http://ns.example.com/not-hdrgm/"
		ns1 = "http://ns.example.com/ns1/"
	)
	var names []string
	for _, pr := range p.props {
		names = append(names, "{"+pr.name.Space+"}"+pr.name.Local)
	}
	want := []string{
		"{" + xmp + "}CreatorTool", "{" + xmp + "}Rating", "{" + dc + "}title", "{" + dc + "}creator",
		"{" + ex + "}Caption", "{" + ex + "}Flash", "{" + ns1 + "}Note", "{http://ns.example.com/default/}Licence",
	}
	if !slices.Equal(names, want) {
		t.Errorf("properties %q, want %q", names, want)
	}
	if got := p.props[0].value; got != "tool & <version> \"1\"\t\n\r" {
		t.Errorf("CreatorTool %q", got)
	}
	if p.props[4].lang != "en" || p.props[0].lang != "" {
		t.Errorf("xml:lang %q and %q, want en and none", p.props[4].lang, p.props[0].lang)
	}
	if p.prefixes[dc] != "Container" || p.prefixes[ex] != "hdrgm" {
		t.Errorf("prefixes %v", p.prefixes)
	}
	for _, ns := range p.namespaces() {
		if ns == nsHDRGM || ns == nsContainer || ns == nsItem {
			t.Errorf("the namespace %s in a packet that binds only its prefix", ns)
		}
	}

	for _, tc := range []struct {
		name, xmp string
		props     int
		about     string
	}{
		{"rdf-root", `<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description rdf:about="uuid:1" xmlns:a="u:a" a:b="c"/></rdf:RDF>`, 1, "uuid:1"},
		{"empty-xmpmeta", `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`, 0, ""},
		{"xapmeta", `<x:xapmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="` + nsRDF + `"/></x:xapmeta>`, 0, ""},
		{"no-about", `<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:a="u:a" a:b="c"/><rdf:Description rdf:about="" xmlns:a="u:a" a:d="e"/></rdf:RDF>`, 2, ""},
		{"rdf-type", `<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description rdf:type="u:t"/></rdf:RDF>`, 1, ""},
		{"xml-declaration", `<?xml version="1.0" encoding="UTF-8"?><rdf:RDF xmlns:rdf="` + nsRDF + `"/>`, 0, ""},
		{"doctype", `<!DOCTYPE rdf:RDF><rdf:RDF xmlns:rdf="` + nsRDF + `"/>`, 0, ""},
		// A million nested elements, whose prefix is declared at the
		// top, take time linear in their number to read.
		{"deep", `<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:a="u:a"><rdf:Description>` +
			strings.Repeat("<a:b>", 1<<20) + strings.Repeat("</a:b>", 1<<20) + `</rdf:Description></rdf:RDF>`, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := parseRDF([]byte(tc.xmp), math.MaxInt)
			if err != nil || len(p.props) != tc.props || p.about != tc.about {
				t.Errorf("parseRDF = %+v, %v, want %d properties about %q", p, err, tc.props, tc.about)
			}
		})
	}
}

func TestParseRDFErrors(t *testing.T) {
	const rdf = `<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:a="u:a">`
	for _, tc := range []struct{ name, xmp string }{
		{"empty", ""},
		{"text", "not XML"},
		{"unclosed", rdf},
		{"mismatched", rdf + `</rdf:Description>`},
		{"other-root", `<a:b xmlns:a="u:a"/>`},
		{"two-roots", `<rdf:RDF xmlns:rdf="` + nsRDF + `"/><rdf:RDF xmlns:rdf="` + nsRDF + `"/>`},
		{"undeclared-prefix", rdf + `<rdf:Description b:c="d"/></rdf:RDF>`},
		{"unbound-default", `<RDF/>`},
		{"empty-namespace", rdf + `<rdf:Description xmlns:b="" b:c="d"/></rdf:RDF>`},
		{"xml-prefix", rdf + `<rdf:Description xmlns:xml="u:x"/></rdf:RDF>`},
		{"xmlns-prefix", rdf + `<rdf:Description xmlns:xmlns="u:x"/></rdf:RDF>`},
		{"digit-prefix", rdf + `<rdf:Description xmlns:0="u:x"/></rdf:RDF>`},
		{"digit-local-name", rdf + `<rdf:Description a:0=""/></rdf:RDF>`},
		{"text-in-rdf", rdf + `text</rdf:RDF>`},
		{"typed-node", rdf + `<a:Thing rdf:about=""/></rdf:RDF>`},
		{"nested-rdf", `<x:xmpmeta xmlns:x="adobe:ns:meta/"><x:other/></x:xmpmeta>`},
		{"rdf-id", rdf + `<rdf:Description rdf:ID="a"/></rdf:RDF>`},
		{"rdf-node-id", rdf + `<rdf:Description rdf:nodeID="a"/></rdf:RDF>`},
		{"rdf-resource", rdf + `<rdf:Description rdf:resource="u:r"/></rdf:RDF>`},
		{"unqualified-attribute", rdf + `<rdf:Description about=""/></rdf:RDF>`},
		{"xml-base", rdf + `<rdf:Description xml:base="u:b"/></rdf:RDF>`},
		{"xml-base-on-rdf", `<rdf:RDF xmlns:rdf="` + nsRDF + `" xml:base="u:b"/>`},
		{"two-abouts", rdf + `<rdf:Description rdf:about=""/><rdf:Description rdf:about="u:other"/></rdf:RDF>`},
		{"unqualified-property", rdf + `<rdf:Description><title>a</title></rdf:Description></rdf:RDF>`},
		{"rdf-li-property", rdf + `<rdf:Description><rdf:li>a</rdf:li></rdf:Description></rdf:RDF>`},
		{"rdf-description-property", rdf + `<rdf:Description><rdf:Description/></rdf:Description></rdf:RDF>`},
		{"duplicate-attribute", rdf + `<rdf:Description a:b="1" a:b="2"/></rdf:RDF>`},
		{"duplicate-by-namespace", rdf + `<rdf:Description xmlns:c="u:a" a:b="1" c:b="2"/></rdf:RDF>`},
		{"duplicate-in-value", rdf + `<rdf:Description><a:b><a:c a:d="1" a:d="2"/></a:b></rdf:Description></rdf:RDF>`},
		{"property-twice", rdf + `<rdf:Description a:b="1"/><rdf:Description><a:b>2</a:b></rdf:Description></rdf:RDF>`},
		{"text-in-description", rdf + `<rdf:Description>text</rdf:Description></rdf:RDF>`},
		{"latin-1", `<?xml version="1.0" encoding="ISO-8859-1"?><rdf:RDF xmlns:rdf="` + nsRDF + `"/>`},
		{"invalid-utf-8", rdf + `<rdf:Description a:b="` + "\xff" + `"/></rdf:RDF>`},
		{"undefined-entity", rdf + `<rdf:Description a:b="&c;"/></rdf:RDF>`},
		{"directive-in-property", rdf + `<rdf:Description><a:b>1<!ELEMENT c>2</a:b></rdf:Description></rdf:RDF>`},
		{"directive-after-root", `<rdf:RDF xmlns:rdf="` + nsRDF + `"/><!DOCTYPE rdf:RDF>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := parseRDF([]byte(tc.xmp), math.MaxInt)
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Errorf("parseRDF = %+v, %v, want a FormatError", p, err)
			}
		})
	}
}

// TestParseRDFLimit checks the limit of parseRDF: it reads the
// properties of a packet when they are written in as many bytes as the
// limit, since it counts the fewest bytes that they take, in packets
// whose tags are shorter than that, and returns a FormatError for a limit
// of a few bytes, and for a tag one byte longer than the limit, but not
// for one as long.
func TestParseRDFLimit(t *testing.T) {
	for _, xmp := range []string{
		testXMP,
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xml:lang="en" xmlns:a="u:a" rdf:type="u:t" a:b="c&quot;"><a:d>e<a:f a:g="h" j="k"><l/></a:f></a:d><a:i xml:lang="de"/></rdf:Description></rdf:RDF>`,
		// Elements without a namespace, which are written without a
		// prefix, as many as make them longer than the tags.
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:a="u:a"><a:p>` + strings.Repeat("<l/>", 20) + `</a:p></rdf:Description></rdf:RDF>`,
	} {
		p, err := parseRDF([]byte(xmp), math.MaxInt)
		if err != nil {
			t.Fatal(err)
		}
		attrs, elems, _ := p.appendRDF(newRDFPrefixes(map[string]string{"x": nsX, "rdf": nsRDF}), "", math.MaxInt)
		if _, err := parseRDF([]byte(xmp), len(attrs)+len(elems)); err != nil {
			t.Errorf("parseRDF with a limit of the %d bytes the properties are written in: %v", len(attrs)+len(elems), err)
		}
		var fe FormatError
		if _, err := parseRDF([]byte(xmp), 8); !errors.As(err, &fe) {
			t.Errorf("parseRDF with a limit of 8 bytes: %v, want a FormatError", err)
		}
	}
	const n = 300
	open := `<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:z="u:`
	xmp := []byte(open + strings.Repeat("z", n-len(open)-len(`">`)) + `"><rdf:Description xmlns:a="u:a" a:b="c"/></rdf:RDF>`)
	if _, err := parseRDF(xmp, n); err != nil {
		t.Errorf("parseRDF of a tag of %d bytes with a limit of as many: %v", n, err)
	}
	var fe FormatError
	if _, err := parseRDF(xmp, n-1); !errors.As(err, &fe) {
		t.Errorf("parseRDF of a tag of %d bytes with a limit of one byte less: %v, want a FormatError", n, err)
	}
}

// TestPrimaryXMPMerge checks that the packet primaryXMP writes with the
// properties of a packet is read as the container's, and holds those
// properties, saying the same.
func TestPrimaryXMPMerge(t *testing.T) {
	for _, xmp := range []string{
		testXMP,
		`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`,
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description rdf:about="uuid:a&amp;b" xmlns:a="u:a&quot;" a:b="c"/></rdf:RDF>`,
		// A prefix that the generated ones would take.
		`<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:ns1="u:1" xmlns:xmlfoo="u:2"><rdf:Description xmlns:b="u:3" ns1:a="" xmlfoo:b="" b:c=""/></rdf:RDF>`,
		// Prefixes of names that are not ASCII, and of two namespaces.
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:éa="u:a" xmlns:b="u:b" xmlns:c="u:b" éa:日本="1" c:d="2"/></rdf:RDF>`,
		// Text that a comment divides.
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:a="u:a"><a:b>1<!-- c -->2</a:b></rdf:Description></rdf:RDF>`,
		// An rdf:type attribute in the scope of an xml:lang, whose value
		// is an IRI that the language does not apply to.
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xml:lang="en" xmlns:a="u:a" rdf:type="https://example.com/Photo" a:b="c"/></rdf:RDF>`,
		// The namespaces of the wrapper and of RDF as properties.
		`<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:y="adobe:ns:meta/"><rdf:Description rdf:type="u:t"><y:p><rdf:Bag><rdf:li>v</rdf:li></rdf:Bag></y:p></rdf:Description></rdf:RDF>`,
	} {
		p, err := parseRDF([]byte(xmp), math.MaxInt)
		if err != nil {
			t.Fatal(err)
		}
		checkMerged(t, p, 1234)
	}
	// The packet without properties is the container's alone.
	empty, err := parseRDF([]byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`), math.MaxInt)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(mergedXMP(99, empty)), string(mergedXMP(99, nil)); got != want {
		t.Errorf("primaryXMP without properties:\n%s\nwant\n%s", got, want)
	}
}

// mergedXMP returns the packet that primaryXMP writes without a limit.
func mergedXMP(gainMapLength int64, extra *rdfPacket) []byte {
	b, _ := primaryXMP(gainMapLength, extra, math.MaxInt)
	return b
}

// checkMerged checks the packet that primaryXMP writes with the
// properties of p and a gain map image of gainMapLength bytes: it is read
// as the container's, hdrgm:Version and the directory, and parseRDF reads
// from it the properties of p, saying the same, about the same resource.
// primaryXMP writes the same packet with a limit of its length, and
// reports false with one byte less.
func checkMerged(t *testing.T, p *rdfPacket, gainMapLength int) {
	t.Helper()
	merged := mergedXMP(int64(gainMapLength), p)
	if b, ok := primaryXMP(int64(gainMapLength), p, len(merged)); !ok || !bytes.Equal(b, merged) {
		t.Errorf("primaryXMP with a limit of its length: %t\n%s", ok, b)
	}
	if b, ok := primaryXMP(int64(gainMapLength), p, len(merged)-1); ok {
		t.Errorf("primaryXMP with a limit of one byte less than its length:\n%s", b)
	}
	c, err := parseXMP(merged)
	if err != nil {
		t.Fatalf("parseXMP of the merged packet: %v\n%s", err, merged)
	}
	if v, ok := c.version(); !ok || v != "1.0" {
		t.Errorf("hdrgm:Version %q, %t", v, ok)
	}
	if s, ok, err := c.gainMapSpan(100, 100+gainMapLength); err != nil || !ok || s != (span{100, gainMapLength}) {
		t.Errorf("gainMapSpan = %v, %t, %v", s, ok, err)
	}
	q, err := parseRDF(merged, math.MaxInt)
	if err != nil {
		t.Fatalf("parseRDF of the merged packet: %v\n%s", err, merged)
	}
	got, want := canonicalRDF(q, nsHDRGM, nsContainer), canonicalRDF(p)
	if !slices.Equal(got, want) || q.about != p.about {
		t.Errorf("merged packet about %q holds\n%q\nwant about %q\n%q\n%s", q.about, got, p.about, want, merged)
	}
}

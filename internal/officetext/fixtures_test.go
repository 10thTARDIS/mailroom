// SPDX-License-Identifier: AGPL-3.0-only

package officetext

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"fmt"
	"hash/crc32"
	"strings"
	"testing"
)

// Every fixture here is a REAL package built with archive/zip, so the extractor
// reads the same structure Word, Excel and LibreOffice write. A hand-written
// imitation would encode this file's belief about the format, which is the thing
// under test.

type ent struct {
	name string
	data string
}

// zipOf builds a deflated zip from entries, in order.
func zipOf(t testing.TB, ents ...ent) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range ents {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("zip create %q: %v", e.name, err)
		}
		if _, err := w.Write([]byte(e.data)); err != nil {
			t.Fatalf("zip write %q: %v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// odfZip writes the mimetype entry first and STORED, as the ODF spec requires.
func odfZip(t testing.TB, mime string, ents ...ent) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(mime))
	for _, e := range ents {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(e.data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

const (
	nsW = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	nsR = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	nsA = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	nsP = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	nsS = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
)

func contentTypes(extra string) string {
	return xmlHead + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="xml" ContentType="application/xml"/>` + extra + `</Types>`
}

// docxPackage returns a minimal real .docx whose body is the given paragraphs.
func docxPackage(t testing.TB, paras ...string) []byte {
	var body strings.Builder
	for _, p := range paras {
		fmt.Fprintf(&body, `<w:p><w:pPr><w:tabs><w:tab w:val="left" w:pos="720"/></w:tabs></w:pPr><w:r><w:rPr><w:b/></w:rPr><w:t>%s</w:t></w:r></w:p>`, p)
	}
	return zipOf(t,
		ent{"[Content_Types].xml", contentTypes(`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>`)},
		ent{"_rels/.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`},
		ent{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body>` + body.String() + `<w:sectPr/></w:body></w:document>`},
	)
}

func xlsxPackage(t testing.TB) []byte {
	return zipOf(t,
		ent{"[Content_Types].xml", contentTypes(`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>`)},
		ent{"xl/workbook.xml", xmlHead + `<workbook ` + nsS + ` ` + nsR + `><sheets><sheet name="Budget" sheetId="1" r:id="rId1"/><sheet name="Notes" sheetId="2" state="hidden" r:id="rId2"/></sheets></workbook>`},
		ent{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="/xl/worksheets/sheet2.xml"/></Relationships>`},
		ent{"xl/sharedStrings.xml", xmlHead + `<sst ` + nsS + `><si><t>Item</t></si><si><t>Café ☕</t></si><si><r><t>Rich </t></r><r><t>text</t></r></si></sst>`},
		ent{"xl/worksheets/sheet1.xml", xmlHead + `<worksheet ` + nsS + `><sheetData>` +
			`<row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="D1"><v>42</v></c></row>` +
			`<row r="2"><c r="A2" t="s"><v>2</v></c><c r="B2"><f>SUM(1,2)</f><v>3</v></c><c r="C2" t="inlineStr"><is><t>inline</t></is></c><c r="D2" t="b"><v>1</v></c></row>` +
			`<row r="3"></row></sheetData></worksheet>`},
		ent{"xl/worksheets/sheet2.xml", xmlHead + `<worksheet ` + nsS + `><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>secret note</t></is></c></row></sheetData></worksheet>`},
	)
}

func pptxPackage(t testing.TB) []byte {
	slide := func(text string) string {
		return xmlHead + `<p:sld ` + nsP + ` ` + nsA + `><p:cSld><p:spTree><p:sp><p:txBody><a:bodyPr/><a:p><a:pPr><a:tabLst><a:tab pos="10"/></a:tabLst></a:pPr><a:r><a:rPr/><a:t>` + text + `</a:t></a:r></a:p><a:p><a:r><a:t>second line</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
	}
	return zipOf(t,
		ent{"[Content_Types].xml", contentTypes(`<Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/>`)},
		// Presentation order is slide2 then slide1: the order must come from the
		// relationships, not from file names.
		ent{"ppt/presentation.xml", xmlHead + `<p:presentation ` + nsP + ` ` + nsR + `><p:sldIdLst><p:sldId id="256" r:id="rId2"/><p:sldId id="257" r:id="rId1"/></p:sldIdLst></p:presentation>`},
		ent{"ppt/_rels/presentation.xml.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/slide" Target="slides/slide2.xml"/></Relationships>`},
		ent{"ppt/slides/slide1.xml", slide("Closing")},
		ent{"ppt/slides/slide2.xml", slide("Opening")},
	)
}

const (
	odfNS = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"`
)

func odfManifest(extra string) ent {
	return ent{"META-INF/manifest.xml", xmlHead + `<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0">` + extra + `</manifest:manifest>`}
}

func odtPackage(t testing.TB, extra ...ent) []byte {
	content := xmlHead + `<office:document-content ` + odfNS + `><office:scripts/><office:body><office:text>` +
		`<text:h>Title</text:h><text:p>Hello   <text:span>world</text:span><text:tab/>tab<text:line-break/>next</text:p>` +
		`<text:p>Grüße 日本語</text:p>` +
		`<text:p>kept<text:tracked-changes><text:changed-region><text:deletion><text:p>GONE</text:p></text:deletion></text:changed-region></text:tracked-changes></text:p>` +
		`<text:p>pic<draw:frame><svg:title>ALT TITLE</svg:title><draw:image><office:binary-data>QUJD</office:binary-data></draw:image></draw:frame></text:p>` +
		`<table:table><table:table-row><table:table-cell><text:p>c1</text:p></table:table-cell><table:table-cell><text:p>c2</text:p></table:table-cell></table:table-row></table:table>` +
		`</office:text></office:body></office:document-content>`
	ents := []ent{odfManifest(""), {"content.xml", content}}
	return odfZip(t, mimeODT, append(ents, extra...)...)
}

func odsPackage(t testing.TB) []byte {
	content := xmlHead + `<office:document-content ` + odfNS + `><office:body><office:spreadsheet>` +
		`<table:table table:name="Totals"><table:table-row><table:table-cell><text:p>Item</text:p></table:table-cell><table:table-cell table:number-columns-repeated="2"/><table:table-cell><text:p>Qty</text:p><text:p>units</text:p></table:table-cell><table:table-cell table:number-columns-repeated="1000"/></table:table-row>` +
		`<table:table-row table:number-rows-repeated="3"><table:table-cell table:number-columns-repeated="1024"/></table:table-row>` +
		`<table:table-row><table:table-cell><text:p>Tea</text:p></table:table-cell><table:table-cell table:number-columns-repeated="2"><text:p>x</text:p></table:table-cell></table:table-row></table:table>` +
		`<table:table table:name="Second"><table:table-row><table:table-cell><text:p>only</text:p></table:table-cell></table:table-row></table:table>` +
		`</office:spreadsheet></office:body></office:document-content>`
	return odfZip(t, mimeODS, odfManifest(""), ent{"content.xml", content})
}

func odpPackage(t testing.TB) []byte {
	content := xmlHead + `<office:document-content ` + odfNS + `><office:body><office:presentation>` +
		`<draw:page draw:name="a"><draw:frame><draw:text-box><text:p>First slide</text:p></draw:text-box></draw:frame></draw:page>` +
		`<draw:page draw:name="b"><draw:frame><draw:text-box><text:p>Second slide</text:p></draw:text-box></draw:frame></draw:page>` +
		`</office:presentation></office:body></office:document-content>`
	return odfZip(t, mimeODP, odfManifest(""), ent{"content.xml", content})
}

// extractBytes runs Extract on an in-memory attachment.
func extractBytes(b []byte, declared, filename string) (Result, error) {
	return Extract(bytes.NewReader(b), int64(len(b)), declared, filename)
}

func extractLim(b []byte, declared, filename string, lim Limits) (Result, error) {
	return ExtractWithLimits(bytes.NewReader(b), int64(len(b)), declared, filename, lim)
}

// rawEntry writes an entry with a hand-chosen header: the compressed bytes are
// supplied as-is, so the header's sizes can LIE about what they decompress to.
func rawZip(t testing.TB, name string, payload []byte, declaredUncompressed uint64, extra ...ent) []byte {
	t.Helper()
	var comp bytes.Buffer
	fw, err := flate.NewWriter(&comp, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(payload)
	_ = fw.Close()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fh := &zip.FileHeader{Name: name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE(payload)}
	fh.CompressedSize64 = uint64(comp.Len())
	fh.UncompressedSize64 = declaredUncompressed
	w, err := zw.CreateRaw(fh)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(comp.Bytes())
	for _, e := range extra {
		w, _ := zw.Create(e.name)
		_, _ = w.Write([]byte(e.data))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

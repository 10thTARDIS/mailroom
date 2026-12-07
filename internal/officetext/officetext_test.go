// SPDX-License-Identifier: AGPL-3.0-only

package officetext

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
)

func mustExtract(t *testing.T, b []byte, declared, filename string) Result {
	t.Helper()
	res, err := extractBytes(b, declared, filename)
	if err != nil {
		t.Fatalf("Extract(%s): %v", filename, err)
	}
	return res
}

func wantRefusal(t *testing.T, err error, want Reason) {
	t.Helper()
	got, ok := ReasonOf(err)
	if !ok {
		t.Fatalf("want a %s refusal, got %v", want, err)
	}
	if got != want {
		t.Fatalf("refusal = %s (%v), want %s", got, err, want)
	}
}

func wantContains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("text lacks %q:\n%s", p, text)
		}
	}
}

func wantAbsent(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if strings.Contains(text, p) {
			t.Errorf("text must not contain %q:\n%s", p, text)
		}
	}
}

// ---- the six formats --------------------------------------------------------

func TestDOCX(t *testing.T) {
	res := mustExtract(t, docxPackage(t, "First paragraph", "Gr\u00fc\u00dfe \u65e5\u672c\u8a9e \u2615"), mimeDOCX, "a.docx")
	if res.Format != FormatDOCX {
		t.Errorf("format = %s", res.Format)
	}
	if want := "First paragraph\nGr\u00fc\u00dfe \u65e5\u672c\u8a9e \u2615"; res.Text != want {
		// The tab stop in pPr must not become a tab character.
		t.Errorf("text = %q, want %q", res.Text, want)
	}
	if res.Characters != len([]rune(res.Text)) || res.BytesRead == 0 {
		t.Errorf("Characters=%d BytesRead=%d", res.Characters, res.BytesRead)
	}
}

func TestDOCXTableCellsAndFootnotes(t *testing.T) {
	doc := xmlHead + `<w:document ` + nsW + `><w:body><w:tbl><w:tr><w:tc><w:p><w:r><w:t>A1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B1</w:t></w:r></w:p></w:tc></w:tr></w:tbl>` +
		`<w:p><w:r><w:t>x</w:t><w:tab/><w:t>y</w:t><w:br/><w:t>z</w:t></w:r><w:del><w:r><w:delText>deleted</w:delText></w:r></w:del></w:p></w:body></w:document>`
	foot := xmlHead + `<w:footnotes ` + nsW + `><w:footnote><w:p><w:r><w:t>a footnote</w:t></w:r></w:p></w:footnote></w:footnotes>`
	b := zipOf(t, ent{"[Content_Types].xml", contentTypes("")}, ent{"word/document.xml", doc}, ent{"word/footnotes.xml", foot})
	res := mustExtract(t, b, mimeDOCX, "t.docx")
	if want := "A1\nB1\nx\ty\nz\n\na footnote"; res.Text != want {
		t.Errorf("text = %q, want %q", res.Text, want)
	}
	wantAbsent(t, res.Text, "deleted")
}

func TestXLSX(t *testing.T) {
	res := mustExtract(t, xlsxPackage(t), mimeXLSX, "b.xlsx")
	want := "Sheet: Budget\nItem\tCaf\u00e9 \u2615\t\t42\nRich text\t3\tinline\tTRUE\n\nSheet: Notes (hidden)\nsecret note"
	if res.Text != want {
		t.Errorf("text = %q\nwant   %q", res.Text, want)
	}
	wantAbsent(t, res.Text, "SUM(")
}

func TestPPTXOrderComesFromTheRelationships(t *testing.T) {
	res := mustExtract(t, pptxPackage(t), mimePPTX, "c.pptx")
	want := "Slide 1\nOpening\nsecond line\n\nSlide 2\nClosing\nsecond line"
	if res.Text != want {
		t.Errorf("text = %q\nwant   %q", res.Text, want)
	}
}

func TestODT(t *testing.T) {
	res := mustExtract(t, odtPackage(t), mimeODT, "d.odt")
	wantContains(t, res.Text, "Title", "Hello world\ttab\nnext", "Gr\u00fc\u00dfe \u65e5\u672c\u8a9e", "kept", "c1\nc2")
	// Deleted tracked text, alt text and base64 image data are not document text.
	wantAbsent(t, res.Text, "GONE", "ALT TITLE", "QUJD")
}

func TestODS(t *testing.T) {
	res := mustExtract(t, odsPackage(t), mimeODS, "e.ods")
	want := "Sheet: Totals\nItem\t\t\tQty units\nTea\tx\tx\nSheet: Second\nonly"
	if res.Text != want {
		t.Errorf("text = %q\nwant   %q", res.Text, want)
	}
}

func TestODP(t *testing.T) {
	res := mustExtract(t, odpPackage(t), mimeODP, "f.odp")
	if want := "Slide 1\nFirst slide\n\nSlide 2\nSecond slide"; res.Text != want {
		t.Errorf("text = %q, want %q", res.Text, want)
	}
}

func TestBidiControlsAreReplacedNotKept(t *testing.T) {
	res := mustExtract(t, docxPackage(t, "invoice\u202Etxt.exe"), mimeDOCX, "a.docx")
	wantAbsent(t, res.Text, "\u202E")
	wantContains(t, res.Text, "invoice\uFFFDtxt.exe")
	// The plain marks real right-to-left text carries are left alone.
	res = mustExtract(t, docxPackage(t, "a\u200Fb"), mimeDOCX, "a.docx")
	wantContains(t, res.Text, "a\u200Fb")
}

// ---- declared type and detection -------------------------------------------

func TestDeclaredTypeOrExtensionAloneIsEnough(t *testing.T) {
	b := docxPackage(t, "hello")
	for _, c := range []struct{ typ, name string }{
		{mimeDOCX, "noext"},
		{"application/octet-stream", "a.docx"},
		{"application/zip", "A.DOCX"},
		{mimeDOCX + "; name=a.docx", "a.docx"},
	} {
		if res := mustExtract(t, b, c.typ, c.name); res.Text != "hello" {
			t.Errorf("%+v: text %q", c, res.Text)
		}
	}
}

func TestMismatchedTypeIsRefused(t *testing.T) {
	docx := docxPackage(t, "hello")
	xlsx := xlsxPackage(t)
	for name, c := range map[string]struct {
		b         []byte
		typ, file string
	}{
		"docx bytes declared xlsx":    {docx, mimeXLSX, "a.xlsx"},
		"xlsx bytes named .docx":      {xlsx, mimeDOCX, "a.docx"},
		"type and extension disagree": {docx, mimeDOCX, "a.xlsx"},
		"odt bytes declared docx":     {odtPackage(t), mimeDOCX, "a.docx"},
		"plain zip":                   {zipOf(t, ent{"hello.txt", "hi"}), mimeDOCX, "a.docx"},
		"text declared as docx":       {[]byte("just some text, not a zip at all"), mimeDOCX, "a.docx"},
		"unknown ODF mimetype":        {odfZip(t, "application/x-evil", ent{"content.xml", "<a/>"}), mimeODT, "a.odt"},
		"OLE file declared as odt":    {append(append([]byte{}, oleMagic...), make([]byte, 600)...), mimeODT, "a.odt"},
		"unsupported declared type":   {docx, "application/pdf", "a.pdf"},
	} {
		_, err := extractBytes(c.b, c.typ, c.file)
		want := ReasonTypeMismatch
		if name == "unsupported declared type" {
			want = ReasonUnsupported
		}
		t.Run(name, func(t *testing.T) { wantRefusal(t, err, want) })
	}
	// Negative control: the same bytes with the honest declaration extract.
	if res := mustExtract(t, docx, mimeDOCX, "a.docx"); res.Text != "hello" {
		t.Errorf("control: %q", res.Text)
	}
}

func TestLegacyFormatsAreRefused(t *testing.T) {
	ole := append(append([]byte{}, oleMagic...), make([]byte, 600)...)
	for _, c := range []struct{ typ, name string }{
		{"application/msword", "a.doc"}, {"application/vnd.ms-excel", "a.xls"},
		{"application/vnd.ms-powerpoint", "a.ppt"}, {"application/octet-stream", "old.DOC"},
		{mimeDOCX, "renamed.xls"},
	} {
		_, err := extractBytes(ole, c.typ, c.name)
		wantRefusal(t, err, ReasonLegacyFormat)
	}
}

// ---- encryption -------------------------------------------------------------

func TestEncryptedPackagesAreRefused(t *testing.T) {
	// A password-protected .docx is an OLE compound file holding an
	// EncryptedPackage stream: the bytes start with the OLE magic, not PK.
	ole := append(append([]byte{}, oleMagic...), make([]byte, 600)...)
	_, err := extractBytes(ole, mimeDOCX, "secret.docx")
	wantRefusal(t, err, ReasonEncrypted)

	// An ODF whose manifest carries encryption data.
	enc := odfZip(t, mimeODT,
		odfManifest(`<manifest:file-entry manifest:full-path="content.xml"><manifest:encryption-data/></manifest:file-entry>`),
		ent{"content.xml", xmlHead + `<office:document-content ` + odfNS + `><office:body><office:text><text:p>x</text:p></office:text></office:body></office:document-content>`})
	_, err = extractBytes(enc, mimeODT, "s.odt")
	wantRefusal(t, err, ReasonEncrypted)
	// Control: the same package with a plain manifest extracts.
	plain := odfZip(t, mimeODT, odfManifest(`<manifest:file-entry manifest:full-path="content.xml"/>`),
		ent{"content.xml", xmlHead + `<office:document-content ` + odfNS + `><office:body><office:text><text:p>x</text:p></office:text></office:body></office:document-content>`})
	if res := mustExtract(t, plain, mimeODT, "s.odt"); res.Text != "x" {
		t.Errorf("control text %q", res.Text)
	}

	// A zip entry with the encryption flag set.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "word/document.xml", Method: zip.Store, Flags: 0x1})
	_, _ = w.Write([]byte("xxxxxxxx"))
	_ = zw.Close()
	_, err = extractBytes(buf.Bytes(), mimeDOCX, "e.docx")
	wantRefusal(t, err, ReasonEncrypted)
}

// ---- macros -----------------------------------------------------------------

func TestMacroEnabledIsRefusedNotStripped(t *testing.T) {
	good := docxPackage(t, "hello")
	if res := mustExtract(t, good, mimeDOCX, "a.docx"); res.Text != "hello" {
		t.Fatalf("control: %q", res.Text)
	}
	// Declared macro-enabled: refused on the declaration alone.
	for _, c := range []struct{ typ, name string }{
		{"application/vnd.ms-word.document.macroEnabled.12", "a.docm"},
		{mimeXLSX, "a.xlsm"}, {mimePPTX, "a.pptm"}, {"application/octet-stream", "a.dotm"},
	} {
		_, err := extractBytes(good, c.typ, c.name)
		wantRefusal(t, err, ReasonMacroEnabled)
	}

	// A package carrying vbaProject.bin, declared as an innocent .docx.
	b := zipOf(t, ent{"[Content_Types].xml", contentTypes("")},
		ent{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>hi</w:t></w:r></w:p></w:body></w:document>`},
		ent{"word/vbaProject.bin", "MACROS"})
	_, err := extractBytes(b, mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMacroEnabled)

	// A .docm renamed .docx still says macroEnabled in its content types.
	ct := contentTypes(`<Override PartName="/word/document.xml" ContentType="application/vnd.ms-word.document.macroEnabled.main+xml"/>`)
	renamed := zipOf(t, ent{"[Content_Types].xml", ct},
		ent{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>hi</w:t></w:r></w:p></w:body></w:document>`})
	_, err = extractBytes(renamed, mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMacroEnabled)

	// Excel 4.0 macro sheets.
	x := zipOf(t, ent{"[Content_Types].xml", contentTypes("")}, ent{"xl/workbook.xml", "<workbook/>"}, ent{"xl/macrosheets/sheet1.xml", "<x/>"})
	_, err = extractBytes(x, mimeXLSX, "a.xlsx")
	wantRefusal(t, err, ReasonMacroEnabled)

	// ODF Basic and Scripts directories.
	for _, dir := range []string{"Basic/Standard/Module1.xml", "Scripts/python/x.py"} {
		o := odtPackage(t, ent{dir, "Sub Main"})
		_, err = extractBytes(o, mimeODT, "a.odt")
		wantRefusal(t, err, ReasonMacroEnabled)
	}
	// Control: the same ODT without the macro store extracts.
	if res := mustExtract(t, odtPackage(t), mimeODT, "a.odt"); !strings.Contains(res.Text, "Title") {
		t.Errorf("control: %q", res.Text)
	}
}

// ---- bounds, each with a negative control -----------------------------------

func TestZipBombIsRefusedAndMemoryStaysBounded(t *testing.T) {
	// ~96 MiB of 'a' inside one <w:t>: deflates to ~100 KB.
	const decompressed = 96 << 20
	// Built in a closure so the 96 MiB string is unreachable (collectable) before
	// the memory measurement below.
	b := func() []byte {
		doc := xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>` + strings.Repeat("a", decompressed) + `</w:t></w:r></w:p></w:body></w:document>`
		return rawZip(t, "word/document.xml", []byte(doc), uint64(len(doc)), ent{"[Content_Types].xml", contentTypes("")})
	}()
	if len(b) > 1<<20 {
		t.Fatalf("fixture is %d bytes compressed; it is not a bomb", len(b))
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := extractBytes(b, mimeDOCX, "bomb.docx")
	runtime.ReadMemStats(&after)
	wantRefusal(t, err, ReasonTooLarge)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 64<<20 {
		t.Errorf("extraction allocated %d MiB before refusing", grew>>20)
	}

	// Control: the same structure under the cap extracts.
	small := docxPackage(t, strings.Repeat("a", 900_000))
	if res := mustExtract(t, small, mimeDOCX, "ok.docx"); res.Characters != 900_000 {
		t.Errorf("control extracted %d characters", res.Characters)
	}
}

// The live counter, not the header: many parts, each honestly under the
// per-entry cap, together past the package total. The text is in <f> formulas, so
// nothing is ever WRITTEN and the output cap cannot be what refuses it.
func TestDecompressedBytesAreCountedAcrossParts(t *testing.T) {
	const sheets = 8
	formula := `<row><c><f>` + strings.Repeat("A", 1<<20) + `</f></c></row>`
	ents := []ent{{"[Content_Types].xml", contentTypes("")}}
	var wb, rels strings.Builder
	for i := 1; i <= sheets; i++ {
		fmt.Fprintf(&wb, `<sheet name="S%d" r:id="rId%d"/>`, i, i)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="x/worksheet" Target="worksheets/s%d.xml"/>`, i, i)
		ents = append(ents, ent{fmt.Sprintf("xl/worksheets/s%d.xml", i), xmlHead + `<worksheet ` + nsS + `><sheetData>` + formula + `</sheetData></worksheet>`})
	}
	ents = append(ents,
		ent{"xl/workbook.xml", xmlHead + `<workbook ` + nsS + ` ` + nsR + `><sheets>` + wb.String() + `</sheets></workbook>`},
		ent{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`})
	b := zipOf(t, ents...)
	// 8 x 1 MiB: under the default total, over a 6 MiB one.
	_, err := extractLim(b, mimeXLSX, "a.xlsx", Limits{MaxTotalBytes: 6 << 20})
	wantRefusal(t, err, ReasonTooLarge)
	res, err := extractBytes(b, mimeXLSX, "a.xlsx")
	if err != nil {
		t.Fatalf("control (default total cap): %v", err)
	}
	if res.BytesRead < 8<<20 {
		t.Errorf("BytesRead = %d, want at least the 8 MiB actually decompressed", res.BytesRead)
	}
}

func TestLimitedReaderCountsWhatItReadsNotWhatTheHeaderSays(t *testing.T) {
	// An endless source behind a reader that is told the entry may be 1 KiB.
	r := &run{lim: Limits{MaxEntryBytes: 1 << 10, MaxTotalBytes: 1 << 30}.withDefaults()}
	r.deadline = r.lim.now().Add(time.Hour)
	lr := &limitedReader{r: r, src: endless{}, left: r.lim.MaxEntryBytes}
	buf := make([]byte, 512)
	var read int
	var err error
	for err == nil && read < 1<<20 {
		var n int
		n, err = lr.Read(buf)
		read += n
	}
	wantRefusal(t, r.asRefusal(err), ReasonTooLarge)
	if read > 2<<10 {
		t.Errorf("read %d bytes past a 1 KiB cap", read)
	}
}

type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

// archive/zip refuses an entry that inflates past its header's claim; whichever
// layer catches a lying header, the document is refused and never extracted.
func TestLyingHeaderIsRefused(t *testing.T) {
	text := strings.Repeat("b", 4<<20)
	doc := xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`
	ct := ent{"[Content_Types].xml", contentTypes("")}
	lying := rawZip(t, "word/document.xml", []byte(doc), 100, ct)
	_, err := extractBytes(lying, mimeDOCX, "a.docx")
	if r, ok := ReasonOf(err); !ok || (r != ReasonTooLarge && r != ReasonMalformed) {
		t.Fatalf("lying header: %v", err)
	}
	// Control: the same document with an honest header.
	honest := rawZip(t, "word/document.xml", []byte(doc), uint64(len(doc)), ct)
	if res, err := extractLim(honest, mimeDOCX, "a.docx", Limits{MaxOutputChars: 8 << 20}); err != nil || res.Characters != 4<<20 {
		t.Errorf("control: %v", err)
	}
	// An honest header over the per-entry cap is refused on the claim.
	_, err = extractLim(honest, mimeDOCX, "a.docx", Limits{MaxEntryBytes: 1 << 20})
	wantRefusal(t, err, ReasonTooLarge)
}

func TestCompressedSizeIsCapped(t *testing.T) {
	b := docxPackage(t, "hello")
	_, err := extractLim(b, mimeDOCX, "a.docx", Limits{MaxCompressedBytes: int64(len(b)) - 1})
	wantRefusal(t, err, ReasonTooLarge)
	if _, err := extractLim(b, mimeDOCX, "a.docx", Limits{MaxCompressedBytes: int64(len(b))}); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestTooManyEntries(t *testing.T) {
	mk := func(n int) []byte {
		ents := []ent{{"[Content_Types].xml", contentTypes("")},
			{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>hi</w:t></w:r></w:p></w:body></w:document>`}}
		for i := 0; i < n; i++ {
			ents = append(ents, ent{"media/img" + strings.Repeat("x", 1) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26)) + ".png", ""})
		}
		return zipOf(t, ents...)
	}
	_, err := extractLim(mk(300), mimeDOCX, "a.docx", Limits{MaxEntries: 100})
	wantRefusal(t, err, ReasonTooManyEntries)
	if _, err := extractLim(mk(50), mimeDOCX, "a.docx", Limits{MaxEntries: 100}); err != nil {
		t.Errorf("control: %v", err)
	}
	// The count is read from the directory record BEFORE the directory is
	// parsed: a record claiming tens of thousands of entries is refused on the
	// claim, with the default cap.
	_, err = extractBytes(mk(2500), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonTooManyEntries)
}

func TestDeepNestingIsRefused(t *testing.T) {
	nest := func(n int) []byte {
		body := strings.Repeat("<w:sdt>", n) + `<w:p><w:r><w:t>deep</w:t></w:r></w:p>` + strings.Repeat("</w:sdt>", n)
		return zipOf(t, ent{"[Content_Types].xml", contentTypes("")},
			ent{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body>` + body + `</w:body></w:document>`})
	}
	_, err := extractBytes(nest(5000), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonTooDeep)
	if res := mustExtract(t, nest(40), mimeDOCX, "a.docx"); res.Text != "deep" {
		t.Errorf("control: %q", res.Text)
	}
	// The bound is the configured one, exactly.
	_, err = extractLim(nest(40), mimeDOCX, "a.docx", Limits{MaxDepth: 20})
	wantRefusal(t, err, ReasonTooDeep)
}

func TestOutputCapRefusesRatherThanTruncates(t *testing.T) {
	b := docxPackage(t, strings.Repeat("z", 5000))
	_, err := extractLim(b, mimeDOCX, "a.docx", Limits{MaxOutputChars: 4999})
	wantRefusal(t, err, ReasonTooLong)
	res, err := extractLim(b, mimeDOCX, "a.docx", Limits{MaxOutputChars: 5000})
	if err != nil || res.Characters != 5000 {
		t.Errorf("control: %v, %d chars", err, res.Characters)
	}
}

func TestSharedStringExpansionIsCappedByOutput(t *testing.T) {
	// One 10 KB shared string referenced by 5,000 cells: 50 MB of output from a
	// small package. The cap on what is WRITTEN is what stops it.
	var rows strings.Builder
	for i := 1; i <= 5000; i++ {
		rows.WriteString(`<row><c t="s"><v>0</v></c></row>`)
	}
	pkg := func(rows string) []byte {
		return zipOf(t,
			ent{"[Content_Types].xml", contentTypes("")},
			ent{"xl/workbook.xml", xmlHead + `<workbook ` + nsS + ` ` + nsR + `><sheets><sheet name="S" r:id="rId1"/></sheets></workbook>`},
			ent{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="x/worksheet" Target="worksheets/s.xml"/></Relationships>`},
			ent{"xl/sharedStrings.xml", xmlHead + `<sst ` + nsS + `><si><t>` + strings.Repeat("q", 10_000) + `</t></si></sst>`},
			ent{"xl/worksheets/s.xml", xmlHead + `<worksheet ` + nsS + `><sheetData>` + rows + `</sheetData></worksheet>`})
	}
	_, err := extractBytes(pkg(rows.String()), mimeXLSX, "a.xlsx")
	wantRefusal(t, err, ReasonTooLong)
	if res := mustExtract(t, pkg(`<row><c t="s"><v>0</v></c></row>`), mimeXLSX, "a.xlsx"); res.Characters < 10_000 {
		t.Errorf("control: %d chars", res.Characters)
	}
}

func TestTimeout(t *testing.T) {
	b := docxPackage(t, "hello")
	// A clock that advances ten seconds per reading: the 5 s budget is spent at the
	// first read, deterministically.
	var tick time.Time
	slow := Limits{now: func() time.Time { tick = tick.Add(10 * time.Second); return tick }}
	_, err := extractLim(b, mimeDOCX, "a.docx", slow)
	wantRefusal(t, err, ReasonTimeout)
	// Control: the real clock, the same document.
	if _, err := extractLim(b, mimeDOCX, "a.docx", Limits{}); err != nil {
		t.Errorf("control: %v", err)
	}
}

// ---- hostile names, DTDs ----------------------------------------------------

func TestPathTraversalNamesAreIgnoredAndNeverOpened(t *testing.T) {
	doc := xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>real</w:t></w:r></w:p></w:body></w:document>`
	evil := xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>EVIL</w:t></w:r></w:p></w:body></w:document>`
	b := zipOf(t,
		ent{"../word/document.xml", evil},
		ent{"/word/document.xml", evil},
		ent{"..\\word\\document.xml", evil},
		ent{"word/../word/footnotes.xml", evil},
		ent{"C:/word/endnotes.xml", evil},
		ent{"[Content_Types].xml", contentTypes("")},
		ent{"word/document.xml", doc},
	)
	res := mustExtract(t, b, mimeDOCX, "a.docx")
	if res.Text != "real" {
		t.Errorf("text = %q: a hostile entry name must never stand in for a real part", res.Text)
	}
	// Hostile names are ignored, so two of the same name are not a duplicate.
	twice := zipOf(t, ent{"../x", "1"}, ent{"../x", "2"}, ent{"[Content_Types].xml", contentTypes("")}, ent{"word/document.xml", doc})
	if res := mustExtract(t, twice, mimeDOCX, "a.docx"); res.Text != "real" {
		t.Errorf("duplicate hostile names: %q", res.Text)
	}
	// And a package whose ONLY document part has a hostile name has no document.
	only := zipOf(t, ent{"[Content_Types].xml", contentTypes("")}, ent{"../word/document.xml", evil})
	_, err := extractBytes(only, mimeDOCX, "a.docx")
	if err == nil {
		t.Errorf("a package with only a traversal-named document part must not extract")
	}
	for _, name := range []string{"../x", "/x", "a/../b", `a\b`, "", "a\x00b", "C:/x"} {
		if safeEntryName(name) {
			t.Errorf("safeEntryName(%q) = true", name)
		}
	}
	for _, name := range []string{"word/document.xml", "[Content_Types].xml", "a/b.c"} {
		if !safeEntryName(name) {
			t.Errorf("safeEntryName(%q) = false", name)
		}
	}
}

func TestDTDAndEntitiesAreRefusedNotExpanded(t *testing.T) {
	mk := func(doctype, text string) []byte {
		return zipOf(t, ent{"[Content_Types].xml", contentTypes("")},
			ent{"word/document.xml", xmlHead + doctype + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`})
	}
	// An external entity, which a vulnerable parser would resolve to a file.
	xxe := `<!DOCTYPE d [<!ENTITY x SYSTEM "file:///etc/passwd">]>`
	_, err := extractBytes(mk(xxe, "&x;"), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMalformed)
	// Billion laughs: refused at the declaration, so nothing expands.
	laughs := `<!DOCTYPE d [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;">]>`
	_, err = extractBytes(mk(laughs, "&b;"), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMalformed)
	// An entity reference with NO declaration is a syntax error, never an expansion.
	_, err = extractBytes(mk("", "&x;"), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMalformed)
	// A DTD that declares an entity and never uses it, and a bare DOCTYPE: nothing
	// to expand, still refused (so this fails if only the entity error stood guard).
	_, err = extractBytes(mk(`<!DOCTYPE d [<!ENTITY unused "x">]>`, "plain"), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMalformed)
	_, err = extractBytes(mk(`<!DOCTYPE d>`, "plain"), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMalformed)
	if res := mustExtract(t, mk("", "plain"), mimeDOCX, "a.docx"); res.Text != "plain" {
		t.Errorf("control: %q", res.Text)
	}
	// Control: the same document without the DTD, with the predefined entities.
	res := mustExtract(t, mk("", "a &amp; b &lt;c&gt; &#65;"), mimeDOCX, "a.docx")
	if res.Text != "a & b <c> A" {
		t.Errorf("control: %q", res.Text)
	}
}

func TestMalformedDocuments(t *testing.T) {
	for name, b := range map[string][]byte{
		"truncated zip": docxPackage(t, "hello")[:60],
		"bad xml": zipOf(t, ent{"[Content_Types].xml", contentTypes("")},
			ent{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body><w:p>`}),
		"missing main part": zipOf(t, ent{"[Content_Types].xml", contentTypes("")}, ent{"word/styles.xml", "<a/>"}),
		"non-UTF-8 declared": zipOf(t, ent{"[Content_Types].xml", contentTypes("")},
			ent{"word/document.xml", `<?xml version="1.0" encoding="windows-1252"?><w:document ` + nsW + `/>`}),
		"empty": {},
	} {
		_, err := extractBytes(b, mimeDOCX, "a.docx")
		if err == nil {
			t.Errorf("%s: extracted", name)
			continue
		}
		if r, ok := ReasonOf(err); !ok || (r != ReasonMalformed && r != ReasonTypeMismatch) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestNeverPanicsOnGarbage(t *testing.T) {
	good := docxPackage(t, "hello world")
	for i := 0; i < len(good); i += 7 {
		mut := append([]byte(nil), good...)
		mut[i] ^= 0xFF
		_, err := extractBytes(mut, mimeDOCX, "a.docx")
		if err != nil {
			if _, ok := ReasonOf(err); !ok {
				t.Fatalf("byte %d: non-refusal error %v", i, err)
			}
		}
	}
}

func TestEveryReasonHasAMessage(t *testing.T) {
	seen := map[string]Reason{}
	for _, r := range Reasons() {
		m := r.Message()
		if !strings.HasPrefix(m, "Can't preview: ") || len(m) < 30 {
			t.Errorf("%s: message %q", r, m)
		}
		if prev, dup := seen[m]; dup {
			t.Errorf("%s and %s share a message", r, prev)
		}
		seen[m] = r
	}
	var ref *Refusal
	if err := error(refuse(ReasonMacroEnabled, "x")); !errors.As(err, &ref) || ref.Message() != ReasonMacroEnabled.Message() {
		t.Errorf("Refusal.Message")
	}
}

// ---- directory bound (before archive/zip parses it) ------------------------

// tracker is a ReaderAt that records which byte ranges were read.
type tracker struct {
	b      []byte
	ranges [][2]int64
}

func (tr *tracker) ReadAt(p []byte, off int64) (int, error) {
	tr.ranges = append(tr.ranges, [2]int64{off, off + int64(len(p))})
	if off >= int64(len(tr.b)) {
		return 0, io.EOF
	}
	n := copy(p, tr.b[off:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// readIn reports how many bytes were requested inside [lo, hi).
func (tr *tracker) readIn(lo, hi int64) int64 {
	var n int64
	for _, r := range tr.ranges {
		a, b := r[0], r[1]
		if a < lo {
			a = lo
		}
		if b > hi {
			b = hi
		}
		if b > a {
			n += b - a
		}
	}
	return n
}

// manyEntries is a docx with n extra empty entries; it returns the bytes and the
// offsets of its end record and central directory.
func manyEntries(t *testing.T, n int) (b []byte, cdOff, cdSize, eocd int) {
	t.Helper()
	ents := []ent{{"[Content_Types].xml", contentTypes("")},
		{"word/document.xml", xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>hi</w:t></w:r></w:p></w:body></w:document>`}}
	for i := 0; i < n; i++ {
		ents = append(ents, ent{fmt.Sprintf("media/image%05d.png", i), ""})
	}
	b = zipOf(t, ents...)
	eocd = len(b) - 22
	if string(b[eocd:eocd+4]) != "PK\x05\x06" {
		t.Fatal("no end record where expected")
	}
	cdSize = int(binary.LittleEndian.Uint32(b[eocd+12:]))
	cdOff = int(binary.LittleEndian.Uint32(b[eocd+16:]))
	return
}

func TestDirectoryIsBoundedBeforeItIsParsed(t *testing.T) {
	lim := Limits{MaxEntries: 20}
	b, cdOff, _, eocd := manyEntries(t, 2000)

	// (The last 1 KiB is the end-record probe, so it is excluded.)
	// The end record says 3 entries; the directory really holds 2002.
	lie := append([]byte(nil), b...)
	binary.LittleEndian.PutUint16(lie[eocd+8:], 3)
	binary.LittleEndian.PutUint16(lie[eocd+10:], 3)
	tr := &tracker{b: lie}
	_, err := ExtractWithLimits(tr, int64(len(lie)), mimeDOCX, "a.docx", lim.withDefaults())
	wantRefusal(t, err, ReasonTooManyEntries)
	if n := tr.readIn(int64(cdOff), int64(len(lie)-1024)); n != 0 {
		t.Errorf("read %d bytes of the central directory of a package whose directory cannot fit the cap", n)
	}
	// Allocation stays small too: no File was built for the 2002 headers.
	allocs := testing.AllocsPerRun(3, func() {
		_, _ = extractLim(lie, mimeDOCX, "a.docx", lim)
	})
	if allocs > 200 {
		t.Errorf("%v allocations for a refused directory; headers are being parsed", allocs)
	}

	// Control: the same package, honest end record, under a cap that fits.
	if _, err := extractLim(b, mimeDOCX, "a.docx", Limits{MaxEntries: 5000}); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestDirectoryWalkStopsWhereTheDirectoryIsDeclaredToStop(t *testing.T) {
	// The end record declares a directory of only the first 3 records (a size
	// that passes the bound), but records for 400 more follow it.
	b, cdOff, _, eocd := manyEntries(t, 400)
	pos := cdOff
	for i := 0; i < 3; i++ {
		n := int(binary.LittleEndian.Uint16(b[pos+28:]))
		m := int(binary.LittleEndian.Uint16(b[pos+30:]))
		k := int(binary.LittleEndian.Uint16(b[pos+32:]))
		pos += 46 + n + m + k
	}
	short := append([]byte(nil), b...)
	binary.LittleEndian.PutUint16(short[eocd+8:], 3)
	binary.LittleEndian.PutUint16(short[eocd+10:], 3)
	binary.LittleEndian.PutUint32(short[eocd+12:], uint32(pos-cdOff))
	tr := &tracker{b: short}
	res, err := ExtractWithLimits(tr, int64(len(short)), mimeDOCX, "a.docx", Limits{}.withDefaults())
	if err != nil || res.Text != "hi" {
		t.Fatalf("declared-short directory: %v %q", err, res.Text)
	}
	if n := tr.readIn(int64(pos), int64(len(short)-1024)); n != 0 {
		t.Errorf("read %d bytes of directory records past the declared end ", n)
	}
}

func TestZip64SentinelsAreRefused(t *testing.T) {
	b, _, _, eocd := manyEntries(t, 5)
	count := append([]byte(nil), b...)
	binary.LittleEndian.PutUint16(count[eocd+10:], 0xFFFF)
	_, err := extractBytes(count, mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonTooManyEntries)
	size := append([]byte(nil), b...)
	binary.LittleEndian.PutUint32(size[eocd+12:], 0xFFFFFFFF)
	_, err = extractBytes(size, mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMalformed)
	if _, err := extractBytes(b, mimeDOCX, "a.docx"); err != nil {
		t.Errorf("control: %v", err)
	}
}

// ---- ODS repeats ------------------------------------------------------------

func odsWith(t *testing.T, tableBody string) []byte {
	content := xmlHead + `<office:document-content ` + odfNS + `><office:body><office:spreadsheet><table:table table:name="T">` +
		tableBody + `</table:table></office:spreadsheet></office:body></office:document-content>`
	return odfZip(t, mimeODS, odfManifest(""), ent{"content.xml", content})
}

func TestODSRowRepeatIsBoundedByTheOutputCap(t *testing.T) {
	row := func(rep string) string {
		return `<table:table-row table:number-rows-repeated="` + rep + `"><table:table-cell><text:p>x</text:p></table:table-cell></table:table-row>`
	}
	start := time.Now()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := extractBytes(odsWith(t, row("1000000000")), mimeODS, "a.ods")
	runtime.ReadMemStats(&after)
	wantRefusal(t, err, ReasonTooLong)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %s", d)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
		t.Errorf("allocated %d MiB", grew>>20)
	}
	// Control: a modest repeat renders that many rows.
	res := mustExtract(t, odsWith(t, row("3")), mimeODS, "a.ods")
	if res.Text != "Sheet: T\nx\nx\nx" {
		t.Errorf("control: %q", res.Text)
	}
	// A repeated NON-EMPTY cell is bounded the same way.
	cell := `<table:table-row><table:table-cell table:number-columns-repeated="1000000000"><text:p>x</text:p></table:table-cell></table:table-row>`
	_, err = extractBytes(odsWith(t, cell), mimeODS, "a.ods")
	wantRefusal(t, err, ReasonTooLong)
}

// Many rows, each repeated once: the cost of a repeated row must not grow with
// the output already written (it once copied the whole buffer per row).
func TestODSRepeatedRowsAreNotQuadratic(t *testing.T) {
	var body strings.Builder
	line := strings.Repeat("y", 100)
	for i := 0; i < 3000; i++ {
		body.WriteString(`<table:table-row table:number-rows-repeated="2"><table:table-cell><text:p>` + line + `</text:p></table:table-cell></table:table-row>`)
	}
	b := odsWith(t, body.String())
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	res := mustExtract(t, b, mimeODS, "a.ods")
	runtime.ReadMemStats(&after)
	if strings.Count(res.Text, line) != 6000 {
		t.Fatalf("rows = %d, want 6000", strings.Count(res.Text, line))
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 100<<20 {
		t.Errorf("allocated %d MiB for a 600 KB output: repeated rows copy the whole buffer", grew>>20)
	}
}

// Every value archive/zip treats as a ZIP64 trigger, and a ZIP64 locator in
// either place it looks, is refused WITH a ZIP64 reason (a bare "refused" could be
// some other check), and an ordinary package is not.
func TestEveryZip64TriggerIsRefused(t *testing.T) {
	b, cdOff, cdSize, eocd := manyEntries(t, 5)
	if _, err := extractBytes(b, mimeDOCX, "a.docx"); err != nil {
		t.Fatalf("control: %v", err)
	}
	patch := func(f func(p []byte)) []byte {
		p := append([]byte(nil), b...)
		f(p)
		return p
	}
	cases := map[string][]byte{
		"count 0xFFFF":      patch(func(p []byte) { binary.LittleEndian.PutUint16(p[eocd+10:], 0xFFFF) }),
		"size 0xFFFF":       patch(func(p []byte) { binary.LittleEndian.PutUint32(p[eocd+12:], 0xFFFF) }),
		"size 0xFFFFFFFF":   patch(func(p []byte) { binary.LittleEndian.PutUint32(p[eocd+12:], 0xFFFFFFFF) }),
		"offset 0xFFFFFFFF": patch(func(p []byte) { binary.LittleEndian.PutUint32(p[eocd+16:], 0xFFFFFFFF) }),
		// A locator in the file, 20 bytes before the end record.
		"locator before the end record": func() []byte {
			p := append([]byte(nil), b[:eocd]...)
			loc := make([]byte, 20)
			copy(loc, "PK\x06\x07")
			return append(append(p, loc...), b[eocd:]...)
		}(),
		// A locator signature inside the last 20 bytes of the declared directory,
		// where archive/zip looks in the view it is given.
		"locator at the view's position": patch(func(p []byte) { copy(p[cdOff+cdSize-20:], "PK\x06\x07") }),
	}
	for name, p := range cases {
		_, err := extractBytes(p, mimeDOCX, "a.docx")
		var ref *Refusal
		if !errors.As(err, &ref) || !strings.Contains(ref.Detail, "ZIP64") {
			t.Errorf("%s: err = %v, want a ZIP64 refusal", name, err)
		}
	}
}

// ---- amplification found in review -----------------------------------------

// measure runs one extraction and reports wall time and bytes allocated.
func measure(b []byte, mime, name string) (Result, time.Duration, uint64, error) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	res, err := extractLim(b, mime, name, Limits{Timeout: time.Minute})
	d := time.Since(start)
	runtime.ReadMemStats(&after)
	return res, d, after.TotalAlloc - before.TotalAlloc, err
}

const relsNS = `xmlns="http://schemas.openxmlformats.org/package/2006/relationships"`

func TestRepeatedSheetAndSlideIdsAreRefused(t *testing.T) {
	sheetPkg := func(sheets string) []byte {
		return zipOf(t,
			ent{"[Content_Types].xml", contentTypes("")},
			ent{"xl/workbook.xml", xmlHead + `<workbook ` + nsS + ` ` + nsR + `><sheets>` + sheets + `</sheets></workbook>`},
			ent{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="x/worksheet" Target="worksheets/s.xml"/></Relationships>`},
			ent{"xl/worksheets/s.xml", xmlHead + `<worksheet ` + nsS + `><sheetData><row><c><v>1</v></c></row></sheetData></worksheet>`})
	}
	// 100,000 sheets naming one worksheet: it was re-parsed 100,000 times.
	bad := sheetPkg(strings.Repeat(`<sheet name="S" r:id="rId1"/>`, 100_000))
	_, d, alloc, err := measure(bad, mimeXLSX, "a.xlsx")
	wantRefusal(t, err, ReasonMalformed)
	if d > 20*time.Second || alloc > 64<<20 {
		t.Errorf("xlsx repeated ids: %s, %d MiB: still re-parsed", d, alloc>>20)
	}
	// Control: one sheet extracts.
	if res := mustExtract(t, sheetPkg(`<sheet name="S" r:id="rId1"/>`), mimeXLSX, "a.xlsx"); !strings.Contains(res.Text, "Sheet: S") {
		t.Errorf("control: %q", res.Text)
	}

	slidePkg := func(ids string) []byte {
		return zipOf(t,
			ent{"[Content_Types].xml", contentTypes("")},
			ent{"ppt/presentation.xml", xmlHead + `<p:presentation ` + nsP + ` ` + nsR + `><p:sldIdLst>` + ids + `</p:sldIdLst></p:presentation>`},
			ent{"ppt/_rels/presentation.xml.rels", xmlHead + `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="x/slide" Target="slides/slide1.xml"/></Relationships>`},
			ent{"ppt/slides/slide1.xml", xmlHead + `<p:sld ` + nsP + ` ` + nsA + `><p:cSld><p:spTree><p:sp><p:txBody><a:p><a:r><a:t>x</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`})
	}
	var ids strings.Builder
	for i := 0; i < 100_000; i++ {
		fmt.Fprintf(&ids, `<p:sldId id="%d" r:id="rId1"/>`, 256+i)
	}
	_, d, alloc, err = measure(slidePkg(ids.String()), mimePPTX, "a.pptx")
	wantRefusal(t, err, ReasonMalformed)
	if d > 20*time.Second || alloc > 64<<20 {
		t.Errorf("pptx repeated ids: %s, %d MiB", d, alloc>>20)
	}
	if res := mustExtract(t, slidePkg(`<p:sldId id="256" r:id="rId1"/>`), mimePPTX, "a.pptx"); !strings.Contains(res.Text, "Slide 1") {
		t.Errorf("control: %q", res.Text)
	}
	// More sheets than the package has entries is refused even with distinct ids.
	var many strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&many, `<sheet name="S" r:id="rX%d"/>`, i)
	}
	_, err = extractBytes(sheetPkg(many.String()), mimeXLSX, "a.xlsx")
	wantRefusal(t, err, ReasonMalformed)
}

func TestODSSpaceRunsInCellsAreNotAmplified(t *testing.T) {
	cell := `<table:table-cell><text:p>` + strings.Repeat(`<text:s text:c="1000"/>`, 16_000) + `</text:p></table:table-cell>`
	b := odsWith(t, `<table:table-row>`+strings.Repeat(cell, 40)+`<table:table-cell><text:p>end</text:p></table:table-cell></table:table-row>`)
	res, d, alloc, err := measure(b, mimeODS, "a.ods")
	if err != nil || !strings.Contains(res.Text, "end") {
		t.Fatalf("err = %v, text %q", err, res.Text)
	}
	if d > 30*time.Second || alloc > 256<<20 {
		t.Errorf("%s, %d MiB: a space run is written to the cell at its claimed width", d, alloc>>20)
	}
	// Control: outside a cell the run is still honoured (and charged).
	odt := odtPackage(t)
	_ = odt
	content := xmlHead + `<office:document-content ` + odfNS + `><office:body><office:text><text:p>a<text:s text:c="3"/>b</text:p></office:text></office:body></office:document-content>`
	res = mustExtract(t, odfZip(t, mimeODT, odfManifest(""), ent{"content.xml", content}), mimeODT, "a.odt")
	if res.Text != "a   b" {
		t.Errorf("odt spaces: %q", res.Text)
	}
}

func TestSharedStringsAreBounded(t *testing.T) {
	pkg := func(n int) []byte {
		return zipOf(t,
			ent{"[Content_Types].xml", contentTypes("")},
			ent{"xl/workbook.xml", xmlHead + `<workbook ` + nsS + ` ` + nsR + `><sheets><sheet name="S" r:id="rId1"/></sheets></workbook>`},
			ent{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships ` + relsNS + `><Relationship Id="rId1" Type="x/worksheet" Target="worksheets/s.xml"/></Relationships>`},
			ent{"xl/sharedStrings.xml", xmlHead + `<sst ` + nsS + `>` + strings.Repeat(`<si/>`, n) + `</sst>`},
			ent{"xl/worksheets/s.xml", xmlHead + `<worksheet ` + nsS + `><sheetData><row><c t="s"><v>0</v></c></row></sheetData></worksheet>`})
	}
	_, _, alloc, err := measure(pkg(3_000_000), mimeXLSX, "a.xlsx")
	wantRefusal(t, err, ReasonTooLarge)
	if alloc > 400<<20 {
		t.Errorf("%d MiB allocated before refusing", alloc>>20)
	}
	if _, err := extractBytes(pkg(1000), mimeXLSX, "a.xlsx"); err != nil {
		t.Errorf("control: %v", err)
	}
}

func TestVBAProjectIsRefusedWhateverTheEntryIsCalled(t *testing.T) {
	doc := xmlHead + `<w:document ` + nsW + `><w:body><w:p><w:r><w:t>hi</w:t></w:r></w:p></w:body></w:document>`
	mk := func(ct, rels string) []byte {
		return zipOf(t,
			ent{"[Content_Types].xml", contentTypes(ct)},
			ent{"_rels/.rels", xmlHead + `<Relationships ` + relsNS + `>` + rels + `</Relationships>`},
			ent{"word/document.xml", doc},
			ent{"word/innocent.dat", "MACROS"})
	}
	okRel := `<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>`
	if _, err := extractBytes(mk("", okRel), mimeDOCX, "a.docx"); err != nil {
		t.Fatalf("control: %v", err)
	}
	_, err := extractBytes(mk(`<Override PartName="/word/innocent.dat" ContentType="application/vnd.ms-office.vbaProject"/>`, okRel), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMacroEnabled)
	_, err = extractBytes(mk("", okRel+`<Relationship Id="rId9" Type="http://schemas.microsoft.com/office/2006/relationships/vbaProject" Target="word/innocent.dat"/>`), mimeDOCX, "a.docx")
	wantRefusal(t, err, ReasonMacroEnabled)
}

func FuzzExtract(f *testing.F) {
	t := &testing.T{}
	f.Add(docxPackage(t, "hello"), uint8(0))
	f.Add(xlsxPackage(t), uint8(1))
	f.Add(pptxPackage(t), uint8(2))
	f.Add(odtPackage(t), uint8(3))
	f.Add(odsPackage(t), uint8(4))
	f.Add(odpPackage(t), uint8(5))
	types := []string{mimeDOCX, mimeXLSX, mimePPTX, mimeODT, mimeODS, mimeODP}
	exts := []string{"a.docx", "a.xlsx", "a.pptx", "a.odt", "a.ods", "a.odp"}
	f.Fuzz(func(t *testing.T, b []byte, k uint8) {
		i := int(k) % len(types)
		res, err := ExtractWithLimits(bytes.NewReader(b), int64(len(b)), types[i], exts[i],
			Limits{MaxOutputChars: 1 << 20, MaxTotalBytes: 8 << 20, MaxEntryBytes: 4 << 20, Timeout: 2 * time.Second})
		if err != nil {
			if _, ok := ReasonOf(err); !ok {
				t.Fatalf("non-refusal error: %v", err)
			}
			return
		}
		if res.Characters > 1<<20 {
			t.Fatalf("output cap exceeded: %d", res.Characters)
		}
	})
}

// SPDX-License-Identifier: AGPL-3.0-only

package officetext

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

func (r *run) extract(f Format) error {
	switch f {
	case FormatDOCX:
		return r.docx()
	case FormatXLSX:
		return r.xlsx()
	case FormatPPTX:
		return r.pptx()
	case FormatODT, FormatODS, FormatODP:
		return r.odf(f)
	}
	return refuse(ReasonUnsupported, "format %q", f)
}

// OOXML elements are matched by LOCAL name only. The transitional and strict
// namespaces differ, and the cost of a document that reuses a local name in some
// other namespace is some odd text in a preview, never a security property.

// skipProps are property subtrees: formatting that carries no text, and (in
// pPr) tab-stop definitions that would otherwise look like tab characters.
var skipProps = map[string]bool{
	"pPr": true, "rPr": true, "sectPr": true, "tblPr": true, "tblGrid": true, "trPr": true,
	"tcPr": true, "bodyPr": true, "lstStyle": true, "spPr": true, "extLst": true,
	// An mc:AlternateContent holds the same content twice, as Choice and Fallback.
	"Fallback": true,
}

// textFlow is the visitor shared by word processing and presentation parts: `t`
// carries text, a paragraph ends a line, a table cell ends a line.
func (r *run) textFlow(inT *int) visitFunc {
	return func(w *walker, tok xml.Token) (bool, error) {
		switch t := tok.(type) {
		case xml.StartElement:
			switch loc := t.Name.Local; {
			case skipProps[loc]:
				return true, nil
			case loc == "t":
				*inT++
			case loc == "tab":
				return false, r.sk.text("\t")
			case loc == "br" || loc == "cr":
				return false, r.sk.newline()
			case loc == "noBreakHyphen":
				return false, r.sk.text("-")
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				if *inT > 0 {
					*inT--
				}
			case "p":
				return false, r.sk.newline()
			case "tc":
				return false, r.sk.ensureNewline()
			}
		case xml.CharData:
			if *inT > 0 {
				return false, r.sk.text(string(t))
			}
		}
		return false, nil
	}
}

func (r *run) docx() error {
	main, ok := r.files["word/document.xml"]
	if !ok {
		return refuse(ReasonMalformed, "no word/document.xml")
	}
	parts := []*zip.File{main}
	for _, name := range []string{"word/footnotes.xml", "word/endnotes.xml"} {
		if f, ok := r.files[name]; ok {
			parts = append(parts, f)
		}
	}
	for i, f := range parts {
		if i > 0 {
			if err := r.sk.newline(); err != nil {
				return err
			}
		}
		inT := 0
		if err := r.walk(f, r.textFlow(&inT)); err != nil {
			return err
		}
	}
	return nil
}

// rel is one entry of a .rels part.
type rel struct{ typ, target string }

// readRels parses a relationships part into id -> (type, target). External
// targets are dropped: we never follow a link.
func (r *run) readRels(name string) (map[string]rel, error) {
	f, ok := r.files[name]
	if !ok {
		return nil, refuse(ReasonMalformed, "missing %s", name)
	}
	out := map[string]rel{}
	err := r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
			id, _ := attr(se, "", "Id")
			typ, _ := attr(se, "", "Type")
			tgt, _ := attr(se, "", "Target")
			if mode, _ := attr(se, "", "TargetMode"); strings.EqualFold(mode, "External") {
				return false, nil
			}
			out[id] = rel{typ: typ, target: tgt}
		}
		return false, nil
	})
	return out, err
}

func (r *run) pptx() error {
	pres, ok := r.files["ppt/presentation.xml"]
	if !ok {
		return refuse(ReasonMalformed, "no ppt/presentation.xml")
	}
	var order []string
	seenIDs := map[string]bool{}
	err := r.walk(pres, func(w *walker, tok xml.Token) (bool, error) {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sldId" {
			for _, a := range se.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					// A slide is named once. A repeated id would make the same part
					// be parsed again for every repeat, and a list longer than the
					// package has entries cannot be made of distinct parts.
					if seenIDs[a.Value] {
						return false, refuse(ReasonMalformed, "slide relationship %q is listed twice", a.Value)
					}
					seenIDs[a.Value] = true
					if len(order) >= len(r.files) {
						return false, refuse(ReasonMalformed, "more slides than the package has parts")
					}
					order = append(order, a.Value)
				}
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	rels, err := r.readRels("ppt/_rels/presentation.xml.rels")
	if err != nil {
		return err
	}
	for i, id := range order {
		rl, ok := rels[id]
		if !ok {
			return refuse(ReasonMalformed, "slide %d names a missing relationship", i+1)
		}
		name, ok := resolveTarget("ppt", rl.target)
		f := r.files[name]
		if !ok || f == nil {
			return refuse(ReasonMalformed, "slide %d part is missing", i+1)
		}
		if i > 0 {
			if err := r.sk.newline(); err != nil {
				return err
			}
		}
		if err := r.sk.text(fmt.Sprintf("Slide %d", i+1)); err != nil {
			return err
		}
		if err := r.sk.newline(); err != nil {
			return err
		}
		inT := 0
		if err := r.walk(f, r.textFlow(&inT)); err != nil {
			return err
		}
	}
	return nil
}

// maxSharedStrings bounds the shared string table.
const maxSharedStrings = 1 << 20

// maxColumns is Excel's column limit; a cell reference beyond it is not a cell.
const maxColumns = 16384

// colIndex turns the letters of a cell reference ("C7" -> 2, "AA1" -> 26).
func colIndex(ref string) (int, bool) {
	n := 0
	i := 0
	for ; i < len(ref); i++ {
		c := ref[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c < 'A' || c > 'Z' {
			break
		}
		n = n*26 + int(c-'A'+1)
		if n > maxColumns {
			return 0, false
		}
	}
	if i == 0 {
		return 0, false
	}
	return n - 1, true
}

func (r *run) sharedStrings() ([]string, error) {
	f, ok := r.files["xl/sharedStrings.xml"]
	if !ok {
		return nil, nil
	}
	var out []string
	var cur strings.Builder
	inT := 0
	// Every item is charged its header plus its text against the entry budget, and
	// the count is capped, so millions of empty items cannot build a huge slice.
	var charged int64
	err := r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				cur.Reset()
			case "rPh", "phoneticPr":
				return true, nil // phonetic guides repeat the text
			case "t":
				inT++
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				charged += 16 + int64(cur.Len())
				if len(out) >= maxSharedStrings || charged > r.lim.MaxEntryBytes {
					return false, refuse(ReasonTooLarge, "too many shared strings")
				}
				out = append(out, cur.String())
			case "t":
				if inT > 0 {
					inT--
				}
			}
		case xml.CharData:
			if inT > 0 {
				if int64(cur.Len())+int64(len(t)) > r.lim.MaxEntryBytes {
					return false, refuse(ReasonTooLarge, "shared string too long")
				}
				cur.Write(t)
			}
		}
		return false, nil
	})
	return out, err
}

type sheetRef struct{ name, state, rid string }

func (r *run) xlsx() error {
	wb, ok := r.files["xl/workbook.xml"]
	if !ok {
		return refuse(ReasonMalformed, "no xl/workbook.xml")
	}
	var sheets []sheetRef
	seenIDs := map[string]bool{}
	err := r.walk(wb, func(w *walker, tok xml.Token) (bool, error) {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sheet" {
			var s sheetRef
			s.name, _ = attr(se, "", "name")
			s.state, _ = attr(se, "", "state")
			for _, a := range se.Attr {
				if a.Name.Local == "id" && a.Name.Space != "" {
					s.rid = a.Value
				}
			}
			// Same two rules as slides: each sheet names its own part, once.
			if seenIDs[s.rid] {
				return false, refuse(ReasonMalformed, "sheet relationship %q is listed twice", s.rid)
			}
			seenIDs[s.rid] = true
			if len(sheets) >= len(r.files) {
				return false, refuse(ReasonMalformed, "more sheets than the package has parts")
			}
			sheets = append(sheets, s)
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	rels, err := r.readRels("xl/_rels/workbook.xml.rels")
	if err != nil {
		return err
	}
	shared, err := r.sharedStrings()
	if err != nil {
		return err
	}
	for i, s := range sheets {
		if i > 0 {
			if err := r.sk.newline(); err != nil {
				return err
			}
		}
		title := "Sheet: " + clean(oneLine(s.name))
		if s.state == "hidden" || s.state == "veryHidden" {
			title += " (hidden)"
		}
		if err := r.sk.text(title); err != nil {
			return err
		}
		if err := r.sk.newline(); err != nil {
			return err
		}
		rl, ok := rels[s.rid]
		if !ok {
			return refuse(ReasonMalformed, "sheet %q names a missing relationship", s.name)
		}
		if !strings.HasSuffix(rl.typ, "/worksheet") {
			continue // a chart sheet or dialog sheet: no cell text
		}
		name, ok := resolveTarget("xl", rl.target)
		f := r.files[name]
		if !ok || f == nil {
			return refuse(ReasonMalformed, "sheet %q part is missing", s.name)
		}
		if err := r.sheet(f, shared); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) sheet(f *zip.File, shared []string) error {
	var (
		rw      rowWriter
		nextCol int
		// the cell being read
		inCell         bool
		cellCol        int
		cellType       string
		v, inl         strings.Builder
		inV, inIS, inT int
	)
	return r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				nextCol = 0
			case "c":
				inCell = true
				cellType, _ = attr(t, "", "t")
				cellCol = nextCol
				if ref, ok := attr(t, "", "r"); ok {
					c, ok := colIndex(ref)
					if !ok {
						return false, refuse(ReasonMalformed, "cell reference %q", ref)
					}
					cellCol = c
				}
				v.Reset()
				inl.Reset()
			case "f":
				return true, nil // formulas are not text
			case "v":
				inV++
			case "is":
				inIS++
			case "rPh":
				return true, nil
			case "t":
				if inIS > 0 {
					inT++
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				if inV > 0 {
					inV--
				}
			case "t":
				if inT > 0 {
					inT--
				}
			case "is":
				if inIS > 0 {
					inIS--
				}
			case "c":
				if !inCell {
					break
				}
				inCell = false
				var val string
				switch cellType {
				case "s":
					idx, err := strconv.Atoi(strings.TrimSpace(v.String()))
					if err != nil || idx < 0 || idx >= len(shared) {
						return false, refuse(ReasonMalformed, "shared string index out of range")
					}
					val = shared[idx]
				case "inlineStr":
					val = inl.String()
				case "b":
					val = map[string]string{"1": "TRUE", "0": "FALSE"}[strings.TrimSpace(v.String())]
				default:
					val = v.String()
				}
				val = oneLine(val)
				nextCol = cellCol + 1
				if val != "" {
					return false, rw.put(r.sk, cellCol, val)
				}
			case "row":
				return false, rw.end(r.sk)
			}
		case xml.CharData:
			if !inCell {
				break
			}
			switch {
			case inT > 0:
				if int64(inl.Len())+int64(len(t)) > r.lim.MaxEntryBytes {
					return false, refuse(ReasonTooLarge, "cell too long")
				}
				inl.Write(t)
			case inV > 0:
				if int64(v.Len())+int64(len(t)) > r.lim.MaxEntryBytes {
					return false, refuse(ReasonTooLarge, "cell too long")
				}
				v.Write(t)
			}
		}
		return false, nil
	})
}

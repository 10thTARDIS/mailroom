// SPDX-License-Identifier: AGPL-3.0-only

package officetext

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
)

const (
	nsOffice = "urn:oasis:names:tc:opendocument:xmlns:office:1.0"
	nsText   = "urn:oasis:names:tc:opendocument:xmlns:text:1.0"
	nsTable  = "urn:oasis:names:tc:opendocument:xmlns:table:1.0"
	nsDraw   = "urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"
)

// odfSkip lists subtrees of content.xml that carry no document text, or text
// that is not the document's: scripts, forms, styles, tracked-change deletions,
// embedded binary data, validation messages.
func odfSkip(n xml.Name) bool {
	switch n.Space {
	case nsOffice:
		switch n.Local {
		case "scripts", "forms", "automatic-styles", "font-face-decls", "binary-data":
			return true
		}
	case nsText:
		switch n.Local {
		case "tracked-changes", "sequence-decls", "variable-decls", "user-field-decls":
			return true
		}
	case nsTable:
		switch n.Local {
		case "content-validations", "named-expressions", "database-ranges":
			return true
		}
	}
	return false
}

// maxRepeat bounds a number-*-repeated attribute as a number; the output cap is
// what bounds what a repeat can actually produce.
const maxRepeat = 1 << 20

func repeatOf(se xml.StartElement, local string) int {
	v, ok := attr(se, nsTable, local)
	if !ok {
		return 1
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 1
	}
	if n > maxRepeat {
		return maxRepeat
	}
	return n
}

// odf reads content.xml. Text is collected only from text nodes whose parent
// element is in the `text` namespace (text:p, text:h, text:span, text:a and the
// field elements), so an svg:title, a math annotation or a base64 blob that sits
// inside a paragraph is never mistaken for document text.
func (r *run) odf(format Format) error {
	f, ok := r.files["content.xml"]
	if !ok {
		return refuse(ReasonMalformed, "no content.xml")
	}
	var (
		para       int // open text:p / text:h elements
		slide      int
		tableDepth int
		// spreadsheet state
		inCell bool
		cell   strings.Builder
		cellN  int
		col    int
		rowRep int
		rowAt  int
		rw     rowWriter
	)
	// emit sends text to the open cell, or straight to the output.
	emit := func(s string) error {
		if inCell {
			if int64(cell.Len())+int64(len(s)) > r.lim.MaxEntryBytes {
				return refuse(ReasonTooLong, "a single cell is too long")
			}
			cell.WriteString(s)
			return nil
		}
		return r.sk.text(s)
	}
	spaceBefore := func() bool {
		if inCell {
			s := cell.String()
			return s == "" || strings.HasSuffix(s, " ")
		}
		return r.sk.atLineStartOrSpace()
	}
	return r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
		switch t := tok.(type) {
		case xml.StartElement:
			if odfSkip(t.Name) {
				return true, nil
			}
			switch {
			case t.Name.Space == nsText && (t.Name.Local == "p" || t.Name.Local == "h"):
				para++
			case t.Name.Space == nsText && t.Name.Local == "tab":
				return false, emit("\t")
			case t.Name.Space == nsText && t.Name.Local == "line-break":
				if inCell {
					return false, emit(" ")
				}
				return false, r.sk.newline()
			case t.Name.Space == nsText && t.Name.Local == "s":
				n := 1
				if v, ok := attr(t, nsText, "c"); ok {
					if c, err := strconv.Atoi(v); err == nil && c > 0 {
						n = c
					}
				}
				if n > 1000 {
					n = 1000
				}
				return false, emit(strings.Repeat(" ", n))
			case t.Name.Space == nsDraw && t.Name.Local == "page" && format == FormatODP:
				slide++
				if slide > 1 {
					if err := r.sk.newline(); err != nil {
						return false, err
					}
				}
				if err := r.sk.text(fmt.Sprintf("Slide %d", slide)); err != nil {
					return false, err
				}
				return false, r.sk.newline()
			case t.Name.Space == nsTable && t.Name.Local == "table" && format == FormatODS:
				tableDepth++
				if tableDepth == 1 {
					name, _ := attr(t, nsTable, "name")
					if err := r.sk.ensureNewline(); err != nil {
						return false, err
					}
					if err := r.sk.text("Sheet: " + oneLine(name)); err != nil {
						return false, err
					}
					return false, r.sk.newline()
				}
			case t.Name.Space == nsTable && t.Name.Local == "table-row" && format == FormatODS && tableDepth == 1:
				rowRep = repeatOf(t, "number-rows-repeated")
				col = 0
				rowAt = r.sk.buf.Len()
				rw = rowWriter{}
			case t.Name.Space == nsTable && format == FormatODS && tableDepth == 1 &&
				(t.Name.Local == "table-cell" || t.Name.Local == "covered-table-cell"):
				inCell = true
				cell.Reset()
				cellN = repeatOf(t, "number-columns-repeated")
			}
		case xml.EndElement:
			switch {
			case t.Name.Space == nsText && (t.Name.Local == "p" || t.Name.Local == "h"):
				if para > 0 {
					para--
				}
				if inCell {
					if s := cell.String(); s != "" && !strings.HasSuffix(s, " ") {
						cell.WriteByte(' ')
					}
					return false, nil
				}
				return false, r.sk.newline()
			case t.Name.Space == nsTable && (t.Name.Local == "table-cell" || t.Name.Local == "covered-table-cell"):
				if format == FormatODS && tableDepth == 1 && inCell {
					inCell = false
					txt := oneLine(cell.String())
					if txt == "" {
						col += cellN
						return false, nil
					}
					for k := 0; k < cellN; k++ {
						if err := rw.put(r.sk, col+k, txt); err != nil {
							return false, err
						}
					}
					col += cellN
					return false, nil
				}
				if format != FormatODS {
					return false, r.sk.ensureNewline()
				}
			case t.Name.Space == nsTable && t.Name.Local == "table-row" && format == FormatODS && tableDepth == 1:
				wrote := rw.wrote
				if err := rw.end(r.sk); err != nil {
					return false, err
				}
				if wrote && rowRep > 1 {
					seg := strings.TrimLeft(r.sk.buf.String()[rowAt:], "\n")
					for k := 1; k < rowRep; k++ {
						if err := r.sk.ensureNewline(); err != nil {
							return false, err
						}
						if err := r.sk.text(seg); err != nil {
							return false, err
						}
					}
				}
			case t.Name.Space == nsTable && t.Name.Local == "table" && format == FormatODS:
				if tableDepth > 0 {
					tableDepth--
				}
			}
		case xml.CharData:
			if para > 0 && w.parent().Space == nsText {
				s := collapseSpace(string(t), spaceBefore())
				if s != "" {
					return false, emit(s)
				}
			}
		}
		return false, nil
	})
}

// SPDX-License-Identifier: AGPL-3.0-only

package officetext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// walker is a bounded XML token walk over one package entry. It tracks the
// element stack so a visitor can ask for its parent, enforces the nesting bound,
// and refuses a DOCTYPE outright.
type walker struct {
	r     *run
	stack []xml.Name
}

// parent is the innermost open element's name, or the zero Name at the root.
func (w *walker) parent() xml.Name {
	if len(w.stack) == 0 {
		return xml.Name{}
	}
	return w.stack[len(w.stack)-1]
}

// visitFunc sees every token (EndElement included, with the element still on the
// stack). Returning skip=true on a StartElement skips its whole subtree without
// further callbacks. A non-nil error aborts the walk.
type visitFunc func(w *walker, tok xml.Token) (skip bool, err error)

// walk streams one entry through encoding/xml and the visitor. The entry is
// never buffered whole: the decoder reads through limitedReader, so the byte
// caps, the time budget and the depth bound all apply as the tokens arrive.
//
// encoding/xml is deliberately left in its safest configuration. Strict is on,
// Entity is nil (an entity it does not know is a syntax error, never an
// expansion), CharsetReader is nil (a non-UTF-8 declaration is an error), and it
// has no DTD machinery at all: it never fetches a DTD or an external entity. A
// <!DOCTYPE> arrives as a Directive token, and it is refused rather than
// interpreted.
func (r *run) walk(f *zip.File, visit visitFunc) error {
	rc, err := r.openEntry(f)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	lr := &limitedReader{r: r, src: rc, left: r.lim.MaxEntryBytes}
	d := xml.NewDecoder(lr)
	w := &walker{r: r}
	skipTo := 0 // stack length of the element being skipped, 0 when not skipping
	for {
		tok, err := d.Token()
		if err != nil {
			if err == io.EOF {
				break
			}
			return r.asRefusal(err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return refuse(ReasonMalformed, "document type declaration (DTD) is not allowed")
		case xml.StartElement:
			if len(w.stack) >= r.lim.MaxDepth {
				return refuse(ReasonTooDeep, "XML nested deeper than %d", r.lim.MaxDepth)
			}
			w.stack = append(w.stack, t.Name)
			if skipTo == 0 {
				skip, err := visit(w, t)
				if err != nil {
					return err
				}
				if skip {
					skipTo = len(w.stack)
				}
			}
		case xml.EndElement:
			if skipTo == 0 {
				if _, err := visit(w, t); err != nil {
					return err
				}
			} else if len(w.stack) == skipTo {
				skipTo = 0
			}
			if len(w.stack) > 0 {
				w.stack = w.stack[:len(w.stack)-1]
			}
		case xml.CharData:
			if skipTo == 0 {
				if _, err := visit(w, t); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// attr returns an attribute by local name (and namespace when space is not "").
func attr(se xml.StartElement, space, local string) (string, bool) {
	for _, a := range se.Attr {
		if a.Name.Local == local && (space == "" || a.Name.Space == space) {
			return a.Value, true
		}
	}
	return "", false
}

// sink collects the extracted text under the output cap. Every write is charged
// BEFORE it lands, and a write that would cross the cap refuses the document: the
// text is never silently shortened. Line breaks are charged only when text
// follows them, so the cap bounds the text itself and not trailing breaks.
type sink struct {
	buf     bytes.Buffer
	runes   int
	max     int
	pending int // line breaks owed before the next text, at most 2
	last    rune
}

func (s *sink) String() string { return s.buf.String() }

// remaining is how many more characters the output cap allows.
func (s *sink) remaining() int { return s.max - s.runes }

func (s *sink) charge(n int) error {
	if s.runes+n > s.max {
		return refuse(ReasonTooLong, "more than %d characters of text", s.max)
	}
	s.runes += n
	return nil
}

// isBidiControl reports the embedding, override and isolate controls. They can
// make the text AFTER them read in a different order from how it is stored, which
// is the same trick as a spoofed file name, so each is replaced by U+FFFD where it
// stood. U+200E and U+200F (the plain marks) are left: real right-to-left text
// carries them.
func isBidiControl(r rune) bool {
	return (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// clean makes a string safe to show as text: no carriage returns, no control
// characters other than tab and newline, no bidi overrides.
func clean(str string) string {
	need := false
	for _, c := range str {
		if c == '\r' || isBidiControl(c) || (unicode.IsControl(c) && c != '\t' && c != '\n') || c == utf8.RuneError {
			need = true
			break
		}
	}
	if !need {
		return str
	}
	var b strings.Builder
	for _, c := range str {
		switch {
		case c == '\r':
		case isBidiControl(c) || (unicode.IsControl(c) && c != '\t' && c != '\n') || c == utf8.RuneError:
			b.WriteRune(0xFFFD)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

func (s *sink) text(str string) error {
	str = clean(str)
	if str == "" {
		return nil
	}
	if err := s.charge(utf8.RuneCountInString(str) + s.pending); err != nil {
		return err
	}
	for ; s.pending > 0; s.pending-- {
		s.buf.WriteByte('\n')
	}
	s.buf.WriteString(str)
	s.last, _ = utf8.DecodeLastRuneInString(str)
	return nil
}

// newline ends a line, collapsing so there is never more than one blank line.
func (s *sink) newline() error {
	if s.buf.Len() > 0 && s.pending < 2 {
		s.pending++
	}
	return nil
}

// ensureNewline ends the current line if there is one.
func (s *sink) ensureNewline() error {
	if s.buf.Len() > 0 && s.pending == 0 {
		s.pending = 1
	}
	return nil
}

func (s *sink) atLineStartOrSpace() bool {
	return s.buf.Len() == 0 || s.pending > 0 || s.last == ' ' || s.last == '\t'
}

// collapseSpace reduces runs of whitespace to one space, as ODF text does, and
// drops a leading space when the output already ends in one (or is empty).
func collapseSpace(s string, prevSpace bool) string {
	var b strings.Builder
	for _, c := range s {
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if prevSpace {
				continue
			}
			b.WriteByte(' ')
			prevSpace = true
			continue
		}
		b.WriteRune(c)
		prevSpace = false
	}
	return b.String()
}

// rowWriter writes one spreadsheet row as tab-separated cells, keeping each
// cell in its column. Tabs are emitted only in front of a cell that has text, so
// an empty row writes nothing at all.
type rowWriter struct {
	tabs  int
	wrote bool
}

func (rw *rowWriter) put(s *sink, col int, txt string) error {
	for rw.tabs < col {
		if err := s.text("\t"); err != nil {
			return err
		}
		rw.tabs++
	}
	rw.wrote = true
	return s.text(txt)
}

func (rw *rowWriter) end(s *sink) error {
	if rw.wrote {
		if err := s.newline(); err != nil {
			return err
		}
	}
	*rw = rowWriter{}
	return nil
}

// oneLine flattens a cell's text onto one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s)), " ")
}

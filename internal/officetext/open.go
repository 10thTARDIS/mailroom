// SPDX-License-Identifier: AGPL-3.0-only

package officetext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"time"
)

// run is one extraction: the limits, the running byte total, the clock, the
// output and the package's entries. It is single-use and not concurrency-safe.
type run struct {
	lim      Limits
	start    time.Time
	deadline time.Time
	total    int64 // decompressed bytes read so far, across every entry
	sk       *sink
	files    map[string]*zip.File
	// fail is the first refusal raised from inside a Read, kept so a decoder
	// that wraps or swallows the reader's error cannot hide it.
	fail *Refusal
}

func (r *run) timedOut() bool { return r.lim.now().After(r.deadline) }

// checkTime is the time budget as an error, for loops that do work without
// reading from an entry.
func (r *run) checkTime() error {
	if r.timedOut() {
		return refuse(ReasonTimeout, "time budget %s spent", r.lim.Timeout)
	}
	return nil
}

// declaredKind is what the sender's claims say a file is.
type declaredKind int

const (
	kindNone declaredKind = iota
	kindSupported
	kindMacro
	kindLegacy
)

const (
	mimeDOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	mimeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	mimePPTX = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	mimeODT  = "application/vnd.oasis.opendocument.text"
	mimeODS  = "application/vnd.oasis.opendocument.spreadsheet"
	mimeODP  = "application/vnd.oasis.opendocument.presentation"
)

var typeFormats = map[string]Format{
	mimeDOCX: FormatDOCX, mimeXLSX: FormatXLSX, mimePPTX: FormatPPTX,
	mimeODT: FormatODT, mimeODS: FormatODS, mimeODP: FormatODP,
}

var extFormats = map[string]Format{
	"docx": FormatDOCX, "xlsx": FormatXLSX, "pptx": FormatPPTX,
	"odt": FormatODT, "ods": FormatODS, "odp": FormatODP,
}

var macroExts = map[string]bool{
	"docm": true, "dotm": true, "xlsm": true, "xltm": true, "xlam": true,
	"pptm": true, "potm": true, "ppsm": true, "ppam": true, "sldm": true,
}

var legacyExts = map[string]bool{
	"doc": true, "dot": true, "xls": true, "xlt": true, "xla": true, "ppt": true,
	"pps": true, "pot": true, "xlsb": true,
}

var legacyTypes = map[string]bool{
	"application/msword": true, "application/vnd.ms-excel": true,
	"application/vnd.ms-powerpoint": true,
}

func normType(declared string) string {
	t, _, _ := strings.Cut(declared, ";")
	return strings.ToLower(strings.TrimSpace(t))
}

func extOf(filename string) string {
	i := strings.LastIndexByte(filename, '.')
	if i < 0 || i == len(filename)-1 {
		return ""
	}
	return strings.ToLower(filename[i+1:])
}

func classifyType(t string) (declaredKind, Format) {
	if f, ok := typeFormats[t]; ok {
		return kindSupported, f
	}
	if strings.Contains(t, "macroenabled") {
		return kindMacro, ""
	}
	if legacyTypes[t] {
		return kindLegacy, ""
	}
	return kindNone, ""
}

func classifyExt(e string) (declaredKind, Format) {
	if f, ok := extFormats[e]; ok {
		return kindSupported, f
	}
	if macroExts[e] {
		return kindMacro, ""
	}
	if legacyExts[e] {
		return kindLegacy, ""
	}
	return kindNone, ""
}

// declare combines the type and the extension into the format the sender claims.
// Macro-enabled outranks legacy outranks a type/extension disagreement.
func declare(declaredType, filename string) (Format, *Refusal) {
	tk, tf := classifyType(normType(declaredType))
	ek, ef := classifyExt(extOf(filename))
	switch {
	case tk == kindMacro || ek == kindMacro:
		return "", refuse(ReasonMacroEnabled, "declared macro-enabled type or extension")
	case tk == kindLegacy || ek == kindLegacy:
		return "", refuse(ReasonLegacyFormat, "declared legacy binary type or extension")
	case tk == kindSupported && ek == kindSupported && tf != ef:
		return "", refuse(ReasonTypeMismatch, "declared type says %s, extension says %s", tf, ef)
	case tk == kindSupported:
		return tf, nil
	case ek == kindSupported:
		return ef, nil
	}
	return "", refuse(ReasonUnsupported, "type %q, extension %q", normType(declaredType), extOf(filename))
}

var oleMagic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

// open runs every check that needs no decompression of document text: the
// declared type, the size, the bytes' magic, the entry count, the entry names
// (macros, encryption) and finally the sniffed format against the declared one.
// It returns the format to extract.
func (r *run) open(src io.ReaderAt, size int64, declaredType, filename string) (Format, error) {
	want, ref := declare(declaredType, filename)
	if ref != nil {
		return "", ref
	}
	if size > r.lim.MaxCompressedBytes {
		return "", refuse(ReasonTooLarge, "attachment is %d bytes, cap %d", size, r.lim.MaxCompressedBytes)
	}
	if size < 4 {
		return "", refuse(ReasonMalformed, "too short")
	}
	head := make([]byte, 8)
	n, _ := src.ReadAt(head, 0)
	head = head[:n]
	switch {
	case bytes.HasPrefix(head, oleMagic):
		// An OLE compound file where a zip package should be: the container
		// Office uses for password-protected OOXML, and for every legacy format.
		if want.isODF() {
			return "", refuse(ReasonTypeMismatch, "OLE container declared as %s", want)
		}
		return "", refuse(ReasonEncrypted, "OLE compound file in place of an OOXML package")
	case !bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return "", refuse(ReasonTypeMismatch, "not a zip package")
	}

	// The central directory is bounded BEFORE archive/zip parses it: it would
	// otherwise read records until the signature stops matching, whatever count
	// the end record claims, allocating a File for each.
	dir, err := peekDirectory(src, size)
	if err != nil {
		return "", err
	}
	if dir.count > r.lim.MaxEntries {
		return "", refuse(ReasonTooManyEntries, "%d entries, cap %d", dir.count, r.lim.MaxEntries)
	}
	if dir.size > int64(r.lim.MaxEntries)*maxDirBytesPerEntry || int64(dir.count)*minDirRecord > dir.size {
		return "", refuse(ReasonTooManyEntries, "central directory of %d bytes does not fit %d entries", dir.size, dir.count)
	}
	zr, err := zip.NewReader(dir.reader(src), dir.virtualSize())
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return "", refuse(ReasonMalformed, "zip directory: %v", err)
	}
	if len(zr.File) != dir.count || len(zr.File) > r.lim.MaxEntries {
		return "", refuse(ReasonTooManyEntries, "directory holds %d entries, end record says %d", len(zr.File), dir.count)
	}

	r.files = make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if f.Flags&0x1 != 0 {
			return "", refuse(ReasonEncrypted, "an entry is encrypted")
		}
		if macroEntry(f.Name, want.isODF()) {
			return "", refuse(ReasonMacroEnabled, "package contains a macro entry")
		}
		// Names are compared, never opened as files. An unsafe name is ignored:
		// it cannot be one of the parts we look for, and it cannot reach a file
		// because nothing here touches the file system.
		if !safeEntryName(f.Name) || strings.HasSuffix(f.Name, "/") {
			continue
		}
		if _, dup := r.files[f.Name]; dup {
			return "", refuse(ReasonMalformed, "duplicate entry name")
		}
		r.files[f.Name] = f
	}

	got, err := r.sniff(want)
	if err != nil {
		return "", err
	}
	if got != want {
		return "", refuse(ReasonTypeMismatch, "declared %s, package is %s", want, got)
	}
	if want.isODF() {
		if err := r.odfNotEncrypted(); err != nil {
			return "", err
		}
	} else if err := r.ooxmlNotMacro(); err != nil {
		return "", err
	}
	return want, nil
}

// macroEntry reports whether a package entry name is a macro store. It looks at
// EVERY name, safe or not: a refusal is the conservative direction.
func macroEntry(name string, odf bool) bool {
	segs := strings.Split(strings.ToLower(name), "/")
	for i, s := range segs {
		switch s {
		case "vbaproject.bin", "vbaprojectsignature.bin", "macrosheets":
			return true
		case "basic", "scripts":
			if odf && i == 0 {
				return true
			}
		}
	}
	return false
}

// sniff decides what the package IS from its content: an ODF mimetype entry, or
// the main part an OOXML package carries.
func (r *run) sniff(want Format) (Format, error) {
	if f, ok := r.files["mimetype"]; ok {
		var b bytes.Buffer
		if err := r.readEntry(f, 256, &b); err != nil {
			return "", err
		}
		if got, ok := typeFormats[strings.TrimSpace(b.String())]; ok && got.isODF() {
			return got, nil
		}
		return "", refuse(ReasonTypeMismatch, "unrecognised ODF mimetype")
	}
	if _, ok := r.files["[Content_Types].xml"]; !ok {
		return "", refuse(ReasonTypeMismatch, "a zip, but neither an OOXML nor an ODF package")
	}
	var found []Format
	for name, f := range map[string]Format{
		"word/document.xml": FormatDOCX, "xl/workbook.xml": FormatXLSX, "ppt/presentation.xml": FormatPPTX,
	} {
		if _, ok := r.files[name]; ok {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		return "", refuse(ReasonTypeMismatch, "OOXML package with %d main parts", len(found))
	}
	return found[0], nil
}

// readEntry copies one entry into w, counting the bytes ACTUALLY decompressed and
// stopping the moment a cap is crossed. max is an extra per-call ceiling (0 for
// none beyond the entry cap).
func (r *run) readEntry(f *zip.File, max int64, w io.Writer) error {
	rc, err := r.openEntry(f)
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	cap := r.lim.MaxEntryBytes
	if max > 0 && max < cap {
		cap = max
	}
	lr := &limitedReader{r: r, src: rc, left: cap}
	if _, err := io.Copy(w, lr); err != nil {
		return r.asRefusal(err)
	}
	return nil
}

// openEntry opens an entry for decompression, refusing early when its HEADER
// already claims more than the cap. The header is a claim, so this is only a
// fast path: limitedReader is the control, and a lying header is tested.
func (r *run) openEntry(f *zip.File) (io.ReadCloser, error) {
	if f.UncompressedSize64 > uint64(r.lim.MaxEntryBytes) {
		return nil, refuse(ReasonTooLarge, "entry header claims %d bytes, cap %d", f.UncompressedSize64, r.lim.MaxEntryBytes)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, refuse(ReasonMalformed, "open entry: %v", err)
	}
	return rc, nil
}

// asRefusal turns any error from reading or decoding into a refusal, preferring
// the one raised inside a Read.
func (r *run) asRefusal(err error) error {
	if r.fail != nil {
		return r.fail
	}
	var ref *Refusal
	if errors.As(err, &ref) {
		return ref
	}
	return refuse(ReasonMalformed, "%v", err)
}

// limitedReader counts the bytes it actually hands out. It is the zip-bomb
// control: the header's claimed size is never consulted here.
type limitedReader struct {
	r    *run
	src  io.Reader
	left int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.r.fail != nil {
		return 0, l.r.fail
	}
	if l.r.timedOut() {
		l.r.fail = refuse(ReasonTimeout, "time budget %s spent", l.r.lim.Timeout)
		return 0, l.r.fail
	}
	n, err := l.src.Read(p)
	l.left -= int64(n)
	l.r.total += int64(n)
	if l.left < 0 {
		l.r.fail = refuse(ReasonTooLarge, "entry decompressed past %d bytes", l.r.lim.MaxEntryBytes)
		return 0, l.r.fail
	}
	if l.r.total > l.r.lim.MaxTotalBytes {
		l.r.fail = refuse(ReasonTooLarge, "package decompressed past %d bytes", l.r.lim.MaxTotalBytes)
		return 0, l.r.fail
	}
	return n, err
}

// ooxmlNotMacro refuses an OOXML package whose content types declare a
// macro-enabled part: a .docm renamed .docx still says so in [Content_Types].xml.
func (r *run) ooxmlNotMacro() error {
	f := r.files["[Content_Types].xml"]
	macro := false
	err := r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
		if se, ok := tok.(xml.StartElement); ok {
			for _, a := range se.Attr {
				v := strings.ToLower(a.Value)
				if a.Name.Local == "ContentType" && (strings.Contains(v, "macroenabled") || strings.Contains(v, "vbaproject")) {
					macro = true
				}
				if a.Name.Local == "PartName" && strings.Contains(v, "vbaproject") {
					macro = true
				}
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if macro {
		return refuse(ReasonMacroEnabled, "content types declare a macro-enabled part")
	}
	// A relationship to a VBA project, whatever its target part is called.
	for name, f := range r.files {
		if !strings.HasSuffix(name, ".rels") {
			continue
		}
		err := r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
			if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
				typ, _ := attr(se, "", "Type")
				if lt := strings.ToLower(typ); strings.HasSuffix(lt, "/vbaproject") || strings.HasSuffix(lt, "/vbaprojectsignature") {
					macro = true
				}
			}
			return false, nil
		})
		if err != nil {
			return err
		}
		if macro {
			return refuse(ReasonMacroEnabled, "a relationship points at a VBA project")
		}
	}
	return nil
}

// odfNotEncrypted refuses an ODF package whose manifest carries encryption data.
func (r *run) odfNotEncrypted() error {
	f, ok := r.files["META-INF/manifest.xml"]
	if !ok {
		return nil
	}
	enc := false
	err := r.walk(f, func(w *walker, tok xml.Token) (bool, error) {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "encryption-data" {
			enc = true
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if enc {
		return refuse(ReasonEncrypted, "manifest carries encryption data")
	}
	return nil
}

// Candidate reports what a part's CLAIMS (declared media type and file name) say
// about it, without reading a byte: the format it names, or the reason it will be
// refused before parsing (macro-enabled, legacy binary, type and extension that
// disagree). ok is false when the claims name no Office or OpenDocument format at
// all (a PDF, an image, a plain zip): such a part is not a candidate for
// extraction and nothing is ever recorded about it.
//
// It is the one definition of "is this attachment one we would read", shared by
// search's enqueue, backfill and report so they cannot disagree with Extract's own
// reading of the same two claims (ADR-058 §9).
func Candidate(declaredType, filename string) (format Format, refused Reason, ok bool) {
	f, ref := declare(declaredType, filename)
	if ref == nil {
		return f, "", true
	}
	if ref.Reason == ReasonUnsupported {
		return "", "", false
	}
	return "", ref.Reason, true
}

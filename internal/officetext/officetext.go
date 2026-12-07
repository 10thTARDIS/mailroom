// SPDX-License-Identifier: AGPL-3.0-only

// Package officetext extracts the TEXT of Office (OOXML) and OpenDocument
// attachments, for preview and, later, for search (ADR-058).
//
// It is an untrusted-input parser running in our own process, so everything in
// it is a bound that fails CLOSED: a document that exceeds one is refused with a
// typed reason ([Refusal]) and a plain-English message, never shortened and
// presented as the whole document.
//
// What it does: archive/zip + encoding/xml over the few parts that carry text,
// pure Go, no CGO, no new dependency (ADR-006). Nothing is ever written to disk,
// an entry name is only ever compared against the names we look for (never used
// as a path), macros and embedded objects are never read, and the XML decoder is
// never given an entity table or a charset reader, so a DOCTYPE is refused and a
// custom entity cannot expand.
//
// What it does not do: layout, images, formatting, formulas, comments' authors,
// or anything that needs to understand a document rather than list its text.
package officetext

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// Format is one of the six document formats this package reads.
type Format string

// The supported formats.
const (
	FormatDOCX Format = "docx"
	FormatXLSX Format = "xlsx"
	FormatPPTX Format = "pptx"
	FormatODT  Format = "odt"
	FormatODS  Format = "ods"
	FormatODP  Format = "odp"
)

func (f Format) isODF() bool { return f == FormatODT || f == FormatODS || f == FormatODP }

// Reason is why a document was refused. The set is closed; a client maps each
// code to a sentence and shows its own generic one for a code it does not know.
type Reason string

// The refusal reasons.
const (
	ReasonTooLarge       Reason = "tooLarge"       // compressed or decompressed bytes over a cap
	ReasonTooManyEntries Reason = "tooManyEntries" // more zip entries than allowed
	ReasonTooDeep        Reason = "tooDeep"        // XML nested deeper than allowed
	ReasonTooLong        Reason = "tooLong"        // more extracted text than allowed
	ReasonTimeout        Reason = "timeout"        // wall-clock budget spent
	ReasonMacroEnabled   Reason = "macroEnabled"   // macros present or declared
	ReasonLegacyFormat   Reason = "legacyFormat"   // .doc/.xls/.ppt and other binary formats
	ReasonEncrypted      Reason = "encrypted"      // password-protected
	ReasonTypeMismatch   Reason = "typeMismatch"   // bytes are not what the name or type says
	ReasonMalformed      Reason = "malformed"      // not a valid package, or invalid XML
	ReasonUnsupported    Reason = "unsupported"    // not one of the six formats
)

// Reasons lists every code, for tests and for the API's documentation.
func Reasons() []Reason {
	return []Reason{ReasonTooLarge, ReasonTooManyEntries, ReasonTooDeep, ReasonTooLong, ReasonTimeout,
		ReasonMacroEnabled, ReasonLegacyFormat, ReasonEncrypted, ReasonTypeMismatch, ReasonMalformed,
		ReasonUnsupported}
}

// Message is the plain-English sentence for a reason, written for the person
// looking at the attachment.
func (r Reason) Message() string {
	switch r {
	case ReasonTooLarge:
		return "Can't preview: this document is too large to preview safely."
	case ReasonTooManyEntries:
		return "Can't preview: this document is made of too many parts."
	case ReasonTooDeep:
		return "Can't preview: this document is nested too deeply."
	case ReasonTooLong:
		return "Can't preview: this document has too much text to preview."
	case ReasonTimeout:
		return "Can't preview: reading this document took too long."
	case ReasonMacroEnabled:
		return "Can't preview: this document contains macros."
	case ReasonLegacyFormat:
		return "Can't preview: this is an older binary Office format. Download it to open it."
	case ReasonEncrypted:
		return "Can't preview: this document is password-protected."
	case ReasonTypeMismatch:
		return "Can't preview: this file is not the kind of document its name says it is."
	case ReasonMalformed:
		return "Can't preview: this document is damaged or not valid."
	case ReasonUnsupported:
		return "Can't preview: this kind of document is not supported."
	}
	return "Can't preview this document."
}

// Refusal is the typed error Extract returns for a document it will not read.
// Detail is for logs and tests; it is never shown to a user and never contains
// document content.
type Refusal struct {
	Reason Reason
	Detail string
}

func (e *Refusal) Error() string {
	if e.Detail == "" {
		return "officetext: refused: " + string(e.Reason)
	}
	return "officetext: refused: " + string(e.Reason) + ": " + e.Detail
}

// Message is the user-facing sentence.
func (e *Refusal) Message() string { return e.Reason.Message() }

func refuse(r Reason, format string, args ...any) *Refusal {
	return &Refusal{Reason: r, Detail: fmt.Sprintf(format, args...)}
}

// ReasonOf reports the refusal reason carried by err, if it carries one.
func ReasonOf(err error) (Reason, bool) {
	var ref *Refusal
	if errors.As(err, &ref) {
		return ref.Reason, true
	}
	return "", false
}

// Limits are every bound, each enforced WHILE READING. ADR-058 §3 justifies each
// number. A zero field means "the default".
type Limits struct {
	// MaxCompressedBytes bounds the attachment itself.
	MaxCompressedBytes int64
	// MaxEntries bounds the zip's entry count, read from the end-of-central-
	// directory record before the directory is parsed.
	MaxEntries int
	// MaxEntryBytes bounds the decompressed bytes read from one entry.
	MaxEntryBytes int64
	// MaxTotalBytes bounds the decompressed bytes read across the whole package.
	MaxTotalBytes int64
	// MaxDepth bounds XML element nesting.
	MaxDepth int
	// MaxOutputChars bounds the extracted text, in characters (runes).
	MaxOutputChars int
	// Timeout bounds wall-clock time for one extraction.
	Timeout time.Duration

	// now is the clock; tests replace it so the timeout is deterministic.
	now func() time.Time
}

// DefaultLimits are the production bounds.
func DefaultLimits() Limits {
	return Limits{
		MaxCompressedBytes: 25 << 20,
		MaxEntries:         2000,
		MaxEntryBytes:      16 << 20,
		MaxTotalBytes:      48 << 20,
		MaxDepth:           128,
		MaxOutputChars:     1_000_000,
		Timeout:            5 * time.Second,
	}
}

func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	if l.MaxCompressedBytes <= 0 {
		l.MaxCompressedBytes = d.MaxCompressedBytes
	}
	if l.MaxEntries <= 0 {
		l.MaxEntries = d.MaxEntries
	}
	if l.MaxEntryBytes <= 0 {
		l.MaxEntryBytes = d.MaxEntryBytes
	}
	if l.MaxTotalBytes <= 0 {
		l.MaxTotalBytes = d.MaxTotalBytes
	}
	if l.MaxDepth <= 0 {
		l.MaxDepth = d.MaxDepth
	}
	if l.MaxOutputChars <= 0 {
		l.MaxOutputChars = d.MaxOutputChars
	}
	if l.Timeout <= 0 {
		l.Timeout = d.Timeout
	}
	if l.now == nil {
		l.now = time.Now
	}
	return l
}

// Result is a successful extraction.
type Result struct {
	Format Format
	// Text is OUR output, built from text nodes; it is never the attachment's
	// bytes. Paragraphs and table cells are separated by line breaks; a
	// spreadsheet lists each sheet by name followed by its cell text.
	Text string
	// Characters is the rune count of Text.
	Characters int
	// BytesRead is the decompressed bytes actually read (counted as read, never
	// taken from a zip header).
	BytesRead int64
}

// Extract reads the text of an Office or OpenDocument attachment under the
// default limits. size is the attachment's length; declaredType and filename are
// the sender's claims, and a document whose bytes disagree with them is refused.
//
// The error is nil, or a *[Refusal]. Extract never panics on hostile input: a
// parser panic is converted to a malformed refusal.
func Extract(r io.ReaderAt, size int64, declaredType, filename string) (Result, error) {
	return ExtractWithLimits(r, size, declaredType, filename, DefaultLimits())
}

// ExtractWithLimits is Extract with explicit bounds.
func ExtractWithLimits(r io.ReaderAt, size int64, declaredType, filename string, lim Limits) (res Result, err error) {
	lim = lim.withDefaults()
	defer func() {
		if p := recover(); p != nil {
			res, err = Result{}, refuse(ReasonMalformed, "parser panic: %v", p)
		}
	}()
	run := &run{lim: lim, start: lim.now()}
	run.deadline = run.start.Add(lim.Timeout)
	run.sk = &sink{max: lim.MaxOutputChars}
	format, err := run.open(r, size, declaredType, filename)
	if err != nil {
		return Result{}, err
	}
	if err := run.extract(format); err != nil {
		return Result{}, err
	}
	text := run.sk.String()
	return Result{Format: format, Text: text, Characters: utf8.RuneCountInString(text), BytesRead: run.total}, nil
}

// peekEntryCount reads the entry count out of the end-of-central-directory
// record WITHOUT parsing the directory, so a zip claiming a million entries is
// refused before archive/zip allocates a File for each. It finds the record the
// way archive/zip does (the last signature whose comment fits), so the two cannot
// disagree about which record is the real one.
func peekEntryCount(r io.ReaderAt, size int64) (int, error) {
	const eocdLen = 22
	if size < eocdLen {
		return 0, refuse(ReasonMalformed, "too short to be a zip")
	}
	n := size
	if n > eocdLen+0xFFFF {
		n = eocdLen + 0xFFFF
	}
	buf := make([]byte, n)
	if _, err := r.ReadAt(buf, size-n); err != nil && !errors.Is(err, io.EOF) {
		return 0, refuse(ReasonMalformed, "read: %v", err)
	}
	for i := len(buf) - eocdLen; i >= 0; i-- {
		if buf[i] == 'P' && buf[i+1] == 'K' && buf[i+2] == 5 && buf[i+3] == 6 {
			comment := int(binary.LittleEndian.Uint16(buf[i+20:]))
			if comment+eocdLen+i > len(buf) {
				continue
			}
			total := int(binary.LittleEndian.Uint16(buf[i+10:]))
			if total == 0xFFFF {
				// zip64: the real count lives elsewhere and is at least 65535.
				return total, nil
			}
			return total, nil
		}
	}
	return 0, refuse(ReasonMalformed, "no zip directory")
}

// safeEntryName reports whether an entry name is one we would ever consider. A
// name is only ever COMPARED, never opened as a file, so this is not what keeps
// a traversal from writing anywhere (nothing writes). It exists so a hostile name
// is ignored rather than matched by accident, and so tests can show it.
func safeEntryName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\x00\\") || strings.HasPrefix(name, "/") {
		return false
	}
	if len(name) >= 2 && name[1] == ':' {
		return false
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

// resolveTarget turns a relationship target into a package entry name. base is
// the directory the relationship file's source lives in (e.g. "xl").
func resolveTarget(base, target string) (string, bool) {
	var name string
	if strings.HasPrefix(target, "/") {
		name = path.Clean(strings.TrimPrefix(target, "/"))
	} else {
		name = path.Clean(path.Join(base, target))
	}
	if !safeEntryName(name) || name == "." {
		return "", false
	}
	return name, true
}

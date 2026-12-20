// SPDX-License-Identifier: AGPL-3.0-only

// Package mdn is Mailroom's reading and writing of RFC 8098 Message
// Disposition Notifications (read receipts).
//
// It has three jobs, all pure functions over bytes already in hand:
//
//   - DetectRequest decides whether an incoming message ASKS for a receipt
//     (Disposition-Notification-To) and whether the request passes RFC 8098's
//     checks, so a client can offer to answer it. It never answers anything.
//   - Parse recognises an incoming MDN (a multipart/report whose report-type is
//     disposition-notification) and recovers what it says: which message it is
//     about, who answered, and the disposition (displayed, deleted, ...).
//   - BuildReport writes the machine-readable part of an MDN Mailroom sends,
//     always with the manual-action / MDN-sent-manually disposition modes:
//     there is deliberately no way to produce an automatic one.
//
// Like internal/dsn, everything here is best-effort and panic-safe by contract.
// Real MDNs are malformed constantly, and one that cannot be parsed must degrade
// to "an ordinary message" and never fail ingest.
package mdn

import (
	"fmt"
	"net/mail"
	"strings"

	"mailroom/internal/mime"
)

// Disposition modes and types, RFC 8098 section 3.2.6. Mailroom sends only the
// manual forms; Parse accepts whatever a correspondent's program wrote.
const (
	ActionManual    = "manual-action"
	ActionAutomatic = "automatic-action"
	SendingManual   = "mdn-sent-manually"
	SendingAuto     = "mdn-sent-automatically"
)

// Types is the closed set of disposition types (RFC 8098 section 3.2.6.2, with
// RFC 9007's `deleted`, `dispatched`, `displayed`, `processed`, plus the two
// RFC 8098 adds: `denied` and `failed`).
var Types = map[string]bool{
	"displayed": true, "dispatched": true, "processed": true,
	"deleted": true, "denied": true, "failed": true,
}

// Problems a request can fail its checks with. The empty string means the
// request passed.
const (
	ProblemMultiple         = "multipleAddresses"
	ProblemInvalid          = "invalidAddress"
	ProblemReturnPath       = "returnPathMismatch"
	ProblemIsReport         = "isReport"
	maxNameLen              = 200
	maxText                 = 4096
	maxField                = 1024
	reportTypeNotification  = "disposition-notification"
	partDispositionNotifier = "message/disposition-notification"
)

// Request is an incoming message's receipt request.
type Request struct {
	// Address is the single address the receipt would go to ("" when the
	// header held none we could use).
	Address string
	// Name is the display name given with it, bounded and unverified.
	Name string
	// Problem is why the request must not be offered: one of the Problem*
	// constants, or "" when it passed every check.
	Problem string
}

// Answerable reports whether the request passed RFC 8098's checks and may be
// offered to the user.
func (r Request) Answerable() bool { return r.Problem == "" && r.Address != "" }

// DetectRequest reports the receipt request an incoming message carries.
// ok is false when the message has no Disposition-Notification-To field at all.
// A request that fails its checks is still returned (ok true, Problem set), so a
// caller can tell "no request" from "a request we refuse to offer".
//
// The checks (RFC 8098 section 2.1 and section 4, applied strictly because
// Mailroom always asks the person first and so can afford to):
//
//   - exactly one field holding exactly one valid address;
//   - when the message has a Return-Path, its address is the same address
//     (case-insensitively). A mismatch is the classic tracking-pixel shape, a
//     receipt asked for on behalf of someone other than the envelope sender;
//   - the message is not itself a report (an MDN or DSN never asks for an MDN,
//     which is what keeps two programs from answering each other forever).
func DetectRequest(m *mime.Message) (req Request, ok bool) {
	defer func() {
		if recover() != nil {
			req, ok = Request{Problem: ProblemInvalid}, true
		}
	}()
	if m == nil {
		return Request{}, false
	}
	const field = "Disposition-Notification-To"
	n := m.Header.FieldCount(field)
	if n == 0 {
		return Request{}, false
	}
	if n > 1 {
		return Request{Problem: ProblemMultiple}, true
	}
	list := m.Header.AddressList(field)
	if len(list) != 1 {
		if len(list) > 1 {
			return Request{Problem: ProblemMultiple}, true
		}
		return Request{Problem: ProblemInvalid}, true
	}
	a := list[0]
	if _, err := mail.ParseAddress(a.Address); err != nil || a.Address == "" || strings.ContainsAny(a.Address, "\r\n") {
		return Request{Problem: ProblemInvalid}, true
	}
	req = Request{Address: a.Address, Name: bound(a.Name, maxNameLen)}

	if rp := m.Header.Get("Return-Path"); rp != "" || m.Header.FieldCount("Return-Path") > 0 {
		path := strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(rp), "<>")))
		if path == "" || path != strings.ToLower(a.Address) {
			req.Problem = ProblemReturnPath
			return req, true
		}
	}
	if isReport(m) {
		req.Problem = ProblemIsReport
	}
	return req, true
}

// isReport reports whether m is a multipart/report (a DSN or an MDN) or carries
// a delivery-status or disposition-notification part.
func isReport(m *mime.Message) bool {
	if m.Structure == nil {
		return false
	}
	if strings.EqualFold(m.Structure.ContentType, "multipart/report") {
		return true
	}
	for _, n := range flatten(m.Structure) {
		switch strings.ToLower(n.ContentType) {
		case partDispositionNotifier, "message/delivery-status", "message/global-delivery-status",
			"message/global-disposition-notification":
			return true
		}
	}
	return false
}

// Report is a parsed incoming MDN.
type Report struct {
	// OriginalMessageID is the Message-ID of the message this MDN answers, with
	// its angle brackets removed. "" when absent.
	OriginalMessageID string
	// FinalRecipient is who answered (addr-type prefix removed).
	FinalRecipient string
	// OriginalRecipient is the address the message was first sent to, when the
	// answering program named it.
	OriginalRecipient string
	// ReportingUA is the answering program, bounded; informational only.
	ReportingUA string
	// ActionMode and SendingMode are lowercased; Type is one of Types, or ""
	// when the Disposition field was missing or named a type we do not know.
	ActionMode, SendingMode, Type string
	// Errors are the Error fields (RFC 8098 section 3.2.7), bounded.
	Errors []string
	// Text is the human-readable part (the first text/plain), bounded.
	Text string
}

// Complete reports whether the report says enough to be recorded: it names the
// message it answers and a disposition type.
func (r Report) Complete() bool { return r.OriginalMessageID != "" && r.Type != "" }

// Parse recognises an MDN and recovers what it says. ok is false when m is not
// an MDN at all. A malformed MDN returns ok true with whatever was recovered;
// the caller records it only when Complete. Parse never panics.
func Parse(m *mime.Message) (rep Report, ok bool) {
	defer func() { _ = recover() }()
	if m == nil || m.Structure == nil {
		return Report{}, false
	}
	nodes := flatten(m.Structure)
	var dn *mime.Structure
	for _, n := range nodes {
		if t := strings.ToLower(n.ContentType); t == partDispositionNotifier || t == "message/global-disposition-notification" {
			dn = n
			break
		}
	}
	rootReport := strings.EqualFold(m.Structure.ContentType, "multipart/report") &&
		strings.EqualFold(strings.TrimSpace(m.Structure.Params["report-type"]), reportTypeNotification)
	if dn == nil && !rootReport {
		return Report{}, false
	}
	ok = true // recognised: everything below is best-effort.
	for _, n := range nodes {
		if strings.EqualFold(n.ContentType, "text/plain") && len(n.Data) > 0 {
			rep.Text = bound(string(n.Data), maxText)
			break
		}
	}
	if dn == nil {
		return rep, ok
	}
	var perMessage bool
	for _, group := range splitGroups(string(dn.Data)) {
		f := parseFields(group)
		if len(f) == 0 {
			continue
		}
		if !perMessage || rep.Type == "" {
			if d := f["disposition"]; d != "" {
				rep.ActionMode, rep.SendingMode, rep.Type = parseDisposition(d)
			}
		}
		if v := f["original-message-id"]; v != "" && rep.OriginalMessageID == "" {
			rep.OriginalMessageID = bound(strings.Trim(strings.TrimSpace(v), "<>"), maxField)
		}
		if v := f["final-recipient"]; v != "" && rep.FinalRecipient == "" {
			rep.FinalRecipient = bound(stripAddrType(v), maxField)
		}
		if v := f["original-recipient"]; v != "" && rep.OriginalRecipient == "" {
			rep.OriginalRecipient = bound(stripAddrType(v), maxField)
		}
		if v := f["reporting-ua"]; v != "" && rep.ReportingUA == "" {
			rep.ReportingUA = bound(v, 200)
		}
		for _, e := range f.errors() {
			if len(rep.Errors) < 5 {
				rep.Errors = append(rep.Errors, bound(e, 512))
			}
		}
		perMessage = true
	}
	return rep, ok
}

// parseDisposition splits "manual-action/MDN-sent-manually; displayed" (with an
// optional "/modifier" after the type) into its three lowercased parts. A type
// outside Types comes back "".
func parseDisposition(v string) (action, sending, typ string) {
	modes, rest, found := strings.Cut(v, ";")
	if !found {
		// Some programs write only the type.
		rest, modes = modes, ""
	}
	if a, s, ok := strings.Cut(modes, "/"); ok {
		action, sending = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(s))
	}
	t, _, _ := strings.Cut(rest, "/")
	t = strings.ToLower(strings.TrimSpace(t))
	if Types[t] {
		typ = t
	}
	return action, sending, typ
}

// BuildInput is what BuildReport writes.
type BuildInput struct {
	// ReportingUA names this program, e.g. "Mailroom".
	ReportingUA string
	// FinalRecipient is the address that read the message (the identity the
	// receipt is sent from).
	FinalRecipient string
	// OriginalRecipient, optional, the address the message was first sent to.
	OriginalRecipient string
	// OriginalMessageID is the Message-ID being answered, with or without brackets.
	OriginalMessageID string
	// Type is the disposition type; it must be in Types.
	Type string
}

// BuildReport renders the body of the message/disposition-notification part
// (RFC 8098 section 3.2). The disposition modes are ALWAYS
// manual-action/MDN-sent-manually: a person pressed Send. Mailroom has no
// automatic mode, by decision, and this function is the one place a
// disposition is written, so there is no path that could write one.
func BuildReport(in BuildInput) ([]byte, error) {
	if !Types[in.Type] {
		return nil, fmt.Errorf("mdn: disposition type %q", in.Type)
	}
	final := oneLine(in.FinalRecipient)
	msgID := strings.Trim(strings.TrimSpace(oneLine(in.OriginalMessageID)), "<>")
	if final == "" || msgID == "" {
		return nil, fmt.Errorf("mdn: a receipt needs the answering address and the original Message-ID")
	}
	var b strings.Builder
	if ua := oneLine(in.ReportingUA); ua != "" {
		b.WriteString("Reporting-UA: " + ua + "\r\n")
	}
	if o := oneLine(in.OriginalRecipient); o != "" {
		b.WriteString("Original-Recipient: rfc822; " + o + "\r\n")
	}
	b.WriteString("Final-Recipient: rfc822; " + final + "\r\n")
	b.WriteString("Original-Message-ID: <" + msgID + ">\r\n")
	b.WriteString("Disposition: manual-action/MDN-sent-manually; " + in.Type + "\r\n")
	return []byte(b.String()), nil
}

// oneLine removes anything that could end a header line.
func oneLine(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", " ", "\n", " ").Replace(s))
}

// ---- small helpers (the same shapes internal/dsn uses) ------------------

func flatten(root *mime.Structure) []*mime.Structure {
	var out []*mime.Structure
	var walk func(n *mime.Structure, depth int)
	walk = func(n *mime.Structure, depth int) {
		if n == nil || depth > 16 {
			return
		}
		out = append(out, n)
		for _, c := range n.SubParts {
			walk(c, depth+1)
		}
	}
	walk(root, 0)
	return out
}

func stripAddrType(v string) string {
	if i := strings.IndexByte(v, ';'); i >= 0 {
		v = v[i+1:]
	}
	return strings.Trim(strings.TrimSpace(v), "<>")
}

func splitGroups(body string) []string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	var groups, cur []string
	flush := func() {
		if len(cur) > 0 {
			groups = append(groups, strings.Join(cur, "\n"))
			cur = nil
		}
	}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			flush()
			continue
		}
		cur = append(cur, l)
	}
	flush()
	return groups
}

// fieldMap is one field group: first value per lowercased name, and every Error.
type fieldMap map[string]string

func (f fieldMap) errors() []string {
	var out []string
	for k, v := range f {
		if strings.HasPrefix(k, "error\x00") {
			out = append(out, v)
		}
	}
	return out
}

func parseFields(group string) fieldMap {
	f := fieldMap{}
	var lines []string
	for _, l := range strings.Split(group, "\n") {
		if l == "" {
			continue
		}
		if (l[0] == ' ' || l[0] == '\t') && len(lines) > 0 {
			lines[len(lines)-1] += " " + strings.TrimSpace(l)
			continue
		}
		lines = append(lines, l)
	}
	nerr := 0
	for _, line := range lines {
		i := strings.IndexByte(line, ':')
		if i <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:i]))
		val := strings.TrimSpace(line[i+1:])
		if key == "error" {
			f[fmt.Sprintf("error\x00%d", nerr)] = val
			nerr++
			continue
		}
		if _, exists := f[key]; !exists {
			f[key] = val
		}
	}
	return f
}

// bound limits s to n runes without splitting one, and drops control
// characters other than newline and tab.
func bound(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// SPDX-License-Identifier: AGPL-3.0-only

package gmailtest

// THE PROBE SIDE OF THE FAKE GMAIL (mailroom-admin gmail-probe).
//
// What the probe needs beyond the sync and writeback models: APPEND (with
// Gmail's meaning: the message lands in the named view AND in All Mail, with a
// fresh X-GM-MSGID), RENAME and DELETE of a label, a LIST that honours its
// pattern, and a record of which MESSAGE every mutating command actually
// touched. The last is the point: Commands() records what was typed, Touched()
// records what the server did it to, so "no STORE, MOVE or EXPUNGE ever
// reached a message the probe did not APPEND" is an assertion about the
// server's state, not about the probe's own bookkeeping.

import (
	"io"
	"regexp"
	"strconv"
	"strings"
)

// LabelRenameNO makes RENAME answer NO (Server.LabelRename).
const LabelRenameNO = "no"

// Touch is one message a mutating command reached.
type Touch struct {
	Cmd     string // "UID STORE", "UID MOVE", "UID COPY", "EXPUNGE"
	Mailbox string // the selected mailbox the command ran in
	UID     uint32
	MsgID   uint64
}

func (s *Server) touch(cmd string, mb *Mailbox, m *Message) {
	s.touched = append(s.touched, Touch{Cmd: cmd, Mailbox: mb.Name, UID: m.UID, MsgID: m.MsgID})
}

// Touched returns every message a STORE, MOVE, COPY or EXPUNGE reached.
func (s *Server) Touched() []Touch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Touch(nil), s.touched...)
}

// NewMsgID returns a fresh X-GM-MSGID for a test's own messages.
func (s *Server) NewMsgID() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.newMsgID()
}

func (s *Server) newMsgID() uint64 {
	if s.nextMsgID == 0 {
		s.nextMsgID = 7_000_000
	}
	s.nextMsgID++
	return s.nextMsgID
}

// SetMsgID changes the X-GM-MSGID of every copy of a message, as if the
// message had been replaced under the probe's feet.
func (s *Server) SetMsgID(from, to uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, mb := range s.mailboxes {
		for _, m := range mb.Messages {
			if m.MsgID == from {
				m.MsgID = to
			}
		}
	}
}

// ReplaceUIDWith makes the message at mailbox/uid a DIFFERENT message (a new
// X-GM-MSGID, new bytes) while keeping the UID — what a UID looks like after
// the mailbox it names was replaced. It returns the new MsgID.
func (s *Server) ReplaceUIDWith(mailbox string, uid uint32) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.message(mailbox, uid)
	m.MsgID = s.newMsgID()
	m.Labels = []string{}
	return m.MsgID
}

// Deliver delivers a message the way mail from outside arrives: into INBOX and
// All Mail with \Inbox, a fresh X-GM-MSGID, and the given From as the envelope
// reports it. It returns the X-GM-MSGID.
func (s *Server) Deliver(from, messageID string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newMsgID()
	s.land("INBOX", &Message{MsgID: id, ThrID: id, From: from, MessageID: messageID, Body: []byte("Subject: delivered\r\n\r\nx")})
	return id
}

// Labels returns the labels (decoded) of the first copy of msgID found in
// mailbox, and whether there is one.
func (s *Server) LabelsOf(mailbox string, msgID uint64) ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mb := s.find(mailbox)
	if mb == nil {
		return nil, false
	}
	for _, m := range mb.Messages {
		if m.MsgID == msgID {
			return append([]string(nil), m.Labels...), true
		}
	}
	return nil, false
}

// land files a new message into the named view and All Mail (lock held), as
// Gmail does for an APPEND or a delivery: the view is a label of the message.
func (s *Server) land(view string, m *Message) {
	dst := s.find(view)
	all := s.special(`\All`)
	if dst == nil || all == nil {
		return
	}
	m.Labels = []string{}
	if strings.EqualFold(dst.Name, "INBOX") {
		m.Labels = append(m.Labels, `\Inbox`)
	} else if dst != all {
		m.Labels = append(m.Labels, dst.Name)
	}
	if dst != all {
		s.add(dst, m)
	}
	s.add(all, m)
}

var literalSize = regexp.MustCompile(`\{(\d+)(\+?)\}\s*$`)

func headerValue(raw []byte, name string) string {
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			return ""
		}
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (c *conn) appendCmd(tag, args string) {
	s := c.s
	name, rest := unquoteArg(args)
	decoded, err := decodeMUTF7(name)
	if err != nil {
		decoded = name
	}
	lm := literalSize.FindStringSubmatch(rest)
	if lm == nil {
		c.put("%s BAD Could not parse command", tag)
		return
	}
	n, _ := strconv.Atoi(lm[1])
	s.mu.Lock()
	known := s.find(decoded) != nil
	s.mu.Unlock()
	if !known {
		c.put("%s NO [TRYCREATE] No folder %s (Failure)", tag, name)
		return
	}
	if lm[2] == "" {
		c.put("+ Ready for literal data")
		_ = c.w.Flush()
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return
	}
	_, _ = c.r.ReadString('\n') // the CRLF that ends the command
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.newMsgID()
	m := &Message{MsgID: id, ThrID: id, Body: body, MessageID: headerValue(body, "Message-ID"), From: ""}
	s.land(decoded, m)
	mb := s.find(decoded)
	uid := uint32(0)
	for _, x := range mb.Messages {
		if x.MsgID == id {
			uid = x.UID
		}
	}
	c.put("%s OK [APPENDUID %d %d] (Success)", tag, mb.UIDValidity, uid)
}

func isSystemName(mb *Mailbox) bool {
	if strings.EqualFold(mb.Name, "INBOX") || strings.HasPrefix(mb.Name, "[Gmail]") {
		return true
	}
	for _, a := range mb.Attrs {
		switch strings.ToLower(a) {
		case `\all`, `\drafts`, `\sent`, `\junk`, `\trash`, `\flagged`, `\important`:
			return true
		}
	}
	return false
}

// relabel renames a label on every message (lock held); to == "" drops it.
func (s *Server) relabel(from, to string) {
	for _, mb := range s.mailboxes {
		for _, m := range mb.Messages {
			var out []string
			changed := false
			for _, l := range m.Labels {
				if strings.EqualFold(l, from) && !strings.HasPrefix(l, `\`) {
					changed = true
					if to != "" {
						out = append(out, to)
					}
					continue
				}
				out = append(out, l)
			}
			if changed {
				if out == nil {
					out = []string{}
				}
				m.Labels, m.WireLabels = out, ""
				s.modseq++
				m.ModSeq = s.modseq
			}
		}
	}
}

func (c *conn) rename(tag, args string) {
	s := c.s
	from, rest := unquoteArg(args)
	to, _ := unquoteArg(rest)
	from, _ = decodeMUTF7(from)
	to, _ = decodeMUTF7(to)
	s.mu.Lock()
	defer s.mu.Unlock()
	mb := s.findFold(from)
	switch {
	case s.LabelRename == LabelRenameNO:
		c.put("%s NO [CANNOT] Rename refused (Failure)", tag)
	case mb == nil:
		c.put("%s NO [NONEXISTENT] Unknown Mailbox: %s (Failure)", tag, from)
	case isSystemName(mb):
		c.put("%s NO [CANNOT] System label (Failure)", tag)
	case s.findFold(to) != nil && s.findFold(to) != mb:
		c.put("%s NO [ALREADYEXISTS] Duplicate folder name %s (Failure)", tag, to)
	default:
		mb.Name = to
		s.relabel(from, to)
		c.put("%s OK Success", tag)
	}
}

func (c *conn) deleteLabel(tag, args string) {
	s := c.s
	name, _ := unquoteArg(args)
	name, _ = decodeMUTF7(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	mb := s.findFold(name)
	switch {
	case mb == nil:
		c.put("%s NO [NONEXISTENT] Unknown Mailbox: %s (Failure)", tag, name)
	case isSystemName(mb):
		c.put("%s NO [CANNOT] System label (Failure)", tag)
	default:
		name = mb.Name
		kept := s.mailboxes[:0]
		for _, x := range s.mailboxes {
			if x != mb {
				kept = append(kept, x)
			}
		}
		s.mailboxes = kept
		if c.selected == mb {
			c.selected = nil
		}
		// A label folder's own copies go; the message itself stays in All
		// Mail (and Trash/Spam), minus the label.
		s.relabel(name, "")
		c.put("%s OK Success", tag)
	}
}

// globMatch is IMAP's LIST pattern with "*" as the only wildcard ("%" is
// treated the same, which is enough for the probe's patterns).
func globMatch(pattern, name string) bool {
	pattern = strings.ReplaceAll(pattern, "%", "*")
	if !strings.Contains(pattern, "*") {
		return pattern == name
	}
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(name, parts[0]) {
		return false
	}
	name = name[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(name, p)
		if i < 0 {
			return false
		}
		name = name[i+len(p):]
	}
	return strings.HasSuffix(name, parts[len(parts)-1])
}

// Messages returns copies of every message in mailbox, in UID order.
func (s *Server) Messages(mailbox string) []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	mb := s.find(mailbox)
	if mb == nil {
		return nil
	}
	out := make([]Message, 0, len(mb.Messages))
	for _, m := range mb.Messages {
		cp := *m
		cp.Labels = append([]string(nil), m.Labels...)
		cp.Flags = append([]string(nil), m.Flags...)
		out = append(out, cp)
	}
	return out
}

// MailboxNames returns every mailbox (and label view) name.
func (s *Server) MailboxNames() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, mb := range s.mailboxes {
		out = append(out, mb.Name)
	}
	return out
}

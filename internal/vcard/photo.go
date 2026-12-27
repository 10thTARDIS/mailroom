// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"bytes"
	"encoding/base64"
	"net/url"
	"strings"
	"time"
)

// photoParams say how the old picture was written, which the new one is not.
// X-ABCROP-RECTANGLE is Apple's cut-out of the old one.
var photoParams = []string{"ENCODING", "VALUE", "TYPE", "MEDIATYPE", "X-ABCROP-RECTANGLE"}

// Photo returns the bytes of the card's picture, whatever they are: nobody has
// looked at them. Without data in the card, link says whether it has an address of
// one, which is never to be opened (ADR-072 section 2).
func (c *Card) Photo() (data []byte, link bool) {
	for _, p := range c.props {
		if p.Name != "PHOTO" || strings.TrimSpace(p.value) == "" {
			continue
		}
		if d := p.photo(); len(d) > 0 {
			return d, false
		}
		link = link || !p.isBase64()
	}
	return nil, link
}

func (p Property) isBase64() bool {
	e := p.param("ENCODING")
	return strings.EqualFold(e, "b") || strings.EqualFold(e, "BASE64")
}

func (p Property) photo() []byte {
	v := strings.TrimSpace(p.value)
	if !p.isBase64() {
		// 4.0 has it in a data: address. Some writers escape its comma or semicolon.
		if len(v) < 5 || !strings.EqualFold(v[:5], "data:") {
			return nil
		}
		head, body, ok := strings.Cut(v, ",")
		head = strings.TrimRight(head, `\ `)
		if !ok || !strings.HasSuffix(strings.ToLower(head), ";base64") {
			return nil
		}
		if v = body; strings.Contains(v, "%") {
			var err error
			if v, err = url.PathUnescape(v); err != nil {
				return nil
			}
		}
	}
	// Folded lines leave blanks behind when a server folds them again.
	v = strings.TrimRight(strings.Join(strings.Fields(v), ""), "=")
	out, err := base64.RawStdEncoding.DecodeString(v)
	if err != nil {
		return nil
	}
	return out
}

// EditPhoto returns the card with this JPEG as its only picture, or with none for
// nil. The receiver stays as it is.
func (c *Card) EditPhoto(jpeg []byte, now time.Time) ([]byte, error) {
	if c.NotUnderstood != "" {
		return nil, ErrReadOnly
	}
	h, value := head{"PHOTO", "ENCODING=b", "TYPE=JPEG"}, base64.StdEncoding.EncodeToString(jpeg)
	if c.Version == "4.0" {
		h, value = head{"PHOTO"}, "data:image/jpeg;base64,"+value
	}
	e := newEditor(c)
	put := len(jpeg) == 0
	for i, p := range c.props {
		switch {
		case p.Name != "PHOTO":
		case put:
			e.remove(i)
		default:
			put = true
			own := headOf(p).without(photoParams...)
			// A type or an encoding without its name goes too.
			for _, part := range own[1:] {
				if strings.Contains(part, "=") {
					h = append(h, part)
				}
			}
			h[0] = own[0]
			e.lines[i] = e.write(h.String(), value)
		}
	}
	if !put {
		e.add("PHOTO", e.write(h.String(), value))
	}
	e.revised(now)
	out := e.bytes()

	// Read it back, as Edit does.
	got, err := Parse(out)
	if err != nil || got.NotUnderstood != "" {
		return nil, ErrInvalid
	}
	if data, link := got.Photo(); link || !bytes.Equal(data, jpeg) {
		return nil, ErrInvalid
	}
	return out, nil
}

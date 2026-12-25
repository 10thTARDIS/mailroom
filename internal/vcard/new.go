// SPDX-License-Identifier: AGPL-3.0-only

package vcard

import (
	"fmt"
	"strings"
	"time"
)

// New writes a card. It is version 3.0, which every address book server takes.
// A value that a card can't hold is left out and returned.
func New(uid, name string, items []Item, now time.Time) (raw []byte, leftOut []Item, err error) {
	if uid == "" || strings.ContainsAny(uid, "\r\n") {
		return nil, nil, fmt.Errorf("%w: a card needs a UID", ErrInvalid)
	}
	c, err := Parse([]byte("BEGIN:VCARD\r\nVERSION:3.0\r\nPRODID:-//Mailroom//Mailroom//EN\r\nUID:" + escape(uid) + "\r\nFN:\r\nN:;;;;\r\nEND:VCARD\r\n"))
	if err != nil {
		return nil, nil, err
	}
	var add []Change
	for _, i := range items {
		// Together with those before it: a card has one birthday.
		if _, err := c.Edit(nil, append(add, Change{New: &i}), now); err != nil {
			leftOut = append(leftOut, i)
			continue
		}
		add = append(add, Change{New: &i})
	}
	raw, err = c.Edit(&name, add, now)
	return raw, leftOut, err
}

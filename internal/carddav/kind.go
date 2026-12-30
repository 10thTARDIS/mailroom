// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"regexp"
	"strings"
)

// CalDAV (RFC 4791) and CardDAV (RFC 6352) are the same protocol with other names in it. So one
// client serves both, and what matters most is decided once: where the password goes, what is
// inside a collection, and how much a server may send. A calendar's events take the place of
// cards here (Card, Cards), and a calendar that of an address book (Book).

// kind is what differs between the two.
type kind struct {
	// service is the DNS service name, and wellKnown the path it stands for (RFC 6764).
	service, wellKnown string
	find, list         string
	multigetOpen       string
	multigetClose      string
	media, contentType string
	most               int
	homes              func(davProp) []string
	is                 func(davProp) bool
	data               func(davProp) string
}

// MaxEvents is the most calendar objects one calendar may hold. Each can be a repeating event.
const MaxEvents = 20_000

var cards = &kind{
	service: "carddavs", wellKnown: "/.well-known/carddav",
	find: `<?xml version="1.0" encoding="utf-8"?>
<propfind xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><prop><resourcetype/><current-user-principal/><C:addressbook-home-set/></prop></propfind>`,
	list: `<?xml version="1.0" encoding="utf-8"?>
<propfind xmlns="DAV:"><prop><resourcetype/><displayname/><current-user-privilege-set/></prop></propfind>`,
	multigetOpen: `<?xml version="1.0" encoding="utf-8"?>
<C:addressbook-multiget xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><prop><getetag/><C:address-data/></prop>`,
	multigetClose: "</C:addressbook-multiget>",
	media:         "text/vcard", contentType: "text/vcard; charset=utf-8",
	most:  MaxCards,
	homes: func(p davProp) []string { return p.HomeSet.List },
	is:    func(p davProp) bool { return p.Type.AddressBook != nil },
	data:  func(p davProp) string { return p.AddressData },
}

var events = &kind{
	service: "caldavs", wellKnown: "/.well-known/caldav",
	find: `<?xml version="1.0" encoding="utf-8"?>
<propfind xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><prop><resourcetype/><current-user-principal/><C:calendar-home-set/></prop></propfind>`,
	list: `<?xml version="1.0" encoding="utf-8"?>
<propfind xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:A="http://apple.com/ns/ical/"><prop><resourcetype/><displayname/><current-user-privilege-set/><C:supported-calendar-component-set/><A:calendar-color/></prop></propfind>`,
	multigetOpen: `<?xml version="1.0" encoding="utf-8"?>
<C:calendar-multiget xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav"><prop><getetag/><C:calendar-data/></prop>`,
	multigetClose: "</C:calendar-multiget>",
	media:         "text/calendar", contentType: "text/calendar; charset=utf-8",
	most:  MaxEvents,
	homes: func(p davProp) []string { return p.CalendarHomeSet.List },
	is:    func(p davProp) bool { return p.Type.Calendar != nil && p.holdsEvents() },
	data:  func(p davProp) string { return p.CalendarData },
}

// NewCalendarClient is NewClient for the calendars of a server.
func NewCalendarClient(t *Transport, server, username, password string, allowedHosts []string) (*Client, error) {
	c, err := NewClient(t, server, username, password, allowedHosts)
	if err != nil {
		return nil, err
	}
	c.kind = events
	return c, nil
}

// holdsEvents: a list of tasks is a calendar, too. One that doesn't say what it holds may have
// events (RFC 4791 section 5.2.3).
func (p davProp) holdsEvents() bool {
	if p.Components == nil {
		return true
	}
	for _, c := range p.Components.List {
		if strings.EqualFold(c.Name, "VEVENT") {
			return true
		}
	}
	return false
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}([0-9A-Fa-f]{2})?$`)

// color is "#rrggbb", or "" for anything else. Apple's has two more digits for how opaque it is.
func (p davProp) color() string {
	c := strings.TrimSpace(p.Color)
	if !hexColor.MatchString(c) {
		return ""
	}
	return strings.ToLower(c[:7])
}

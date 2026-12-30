// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

const calNS = `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav" xmlns:a="http://apple.com/ns/ical/" xmlns:card="urn:ietf:params:xml:ns:carddav">`

func calMulti(check func(body string) bool, responses ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if check != nil && !check(string(b)) {
			http.Error(w, "not asked for", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, calNS+strings.Join(responses, "")+`</d:multistatus>`)
	}
}

func calendarType(more string) string {
	return `<d:resourcetype><d:collection/><c:calendar/></d:resourcetype>` + more
}

func holds(names ...string) string {
	return `<c:supported-calendar-component-set><c:comp name="` + strings.Join(names, `"/><c:comp name="`) + `"/></c:supported-calendar-component-set>`
}

func (f *fake) calendars(tr *Transport, server string) *Client {
	f.t.Helper()
	c, err := NewCalendarClient(tr, server, "ada", "pw", nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func installCalendars(f *fake, host string) {
	f.routes[host+"/.well-known/caldav"] = redirect(301, "/dav/")
	f.routes[host+"/dav/"] = calMulti(nil, props("/dav/", principal("/dav/p/ada/")))
	f.routes[host+"/dav/p/ada/"] = calMulti(func(b string) bool { return strings.Contains(b, "calendar-home-set") },
		props("/dav/p/ada/", homeSet("/wrong/")+`<c:calendar-home-set><d:href>/dav/c/ada/</d:href></c:calendar-home-set>`))
	f.routes[host+"/dav/c/ada/"] = calMulti(nil,
		props("/dav/c/ada/", `<d:resourcetype><d:collection/></d:resourcetype>`),
		props("/dav/c/ada/home/", calendarType(holds("VEVENT", "VTODO")+`<d:displayname>Home</d:displayname><a:calendar-color>#FF8800FF</a:calendar-color>`+writable)),
		props("/dav/c/ada/work/", calendarType(`<d:displayname>Work</d:displayname><a:calendar-color>red;background:url(x)</a:calendar-color>`+readable)),
		props("/dav/c/ada/tasks/", calendarType(holds("VTODO"))),
		props("/dav/c/ada/people/", bookType),
		props("/dav/c/ada/inbox/", `<d:resourcetype><d:collection/><c:schedule-inbox/></d:resourcetype>`))
}

func TestCalendarsAreFound(t *testing.T) {
	want := []Book{
		{URL: "https://cal.example.com/dav/c/ada/home/", Name: "Home", Color: "#ff8800"},
		{URL: "https://cal.example.com/dav/c/ada/work/", Name: "Work", ReadOnly: true},
	}
	for _, how := range []string{"well-known", "DNS"} {
		t.Run(how, func(t *testing.T) {
			f, tr := newFake(t)
			installCalendars(f, "cal.example.com")
			server := "cal.example.com"
			if how == "DNS" {
				server = "example.com"
				f.srv = []*net.SRV{{Target: "cal.example.com.", Port: 443}}
			}
			d, err := f.calendars(tr, server).Discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(d.Books) != 2 || d.Books[0] != want[0] || d.Books[1] != want[1] {
				t.Errorf("%+v", d.Books)
			}
			if how == "DNS" && f.srvName != "_caldavs._tcp.example.com" {
				t.Error(f.srvName)
			}
		})
	}
}

func TestACalendarPasswordGoesNowhereElse(t *testing.T) {
	f, tr := newFake(t)
	f.routes["cal.example.com/.well-known/caldav"] = redirect(302, "https://elsewhere.test/dav/")
	f.routes["elsewhere.test/dav/"] = calMulti(nil)
	_, err := f.calendars(tr, "cal.example.com").Discover(context.Background())
	if h := f.hosts(); err == nil || len(h) != 1 || h[0] != "cal.example.com" {
		t.Errorf("%v, asked %v", err, h)
	}
}

func TestEventsAreFetchedAndWritten(t *testing.T) {
	f, tr := newFake(t)
	const event = "BEGIN:VCALENDAR\nEND:VCALENDAR\n"
	const at = "cal.example.com/dav/c/ada/home/"
	f.routes[at] = calMulti(func(b string) bool {
		return strings.Contains(b, "<C:calendar-multiget") && strings.Contains(b, "<C:calendar-data/>") && strings.HasSuffix(b, "</C:calendar-multiget>")
	},
		props("/dav/c/ada/home/a.ics", `<d:getetag>"1"</d:getetag><c:calendar-data>`+event+`</c:calendar-data>`),
		// Not what was asked for: a card is no event.
		props("/dav/c/ada/home/b.ics", `<d:getetag>"2"</d:getetag><card:address-data>BEGIN:VCARD</card:address-data>`))
	var accept, sent string
	f.routes[at+"b.ics"] = func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			sent = r.Header.Get("Content-Type") + " " + r.Header.Get("If-Match")
			w.WriteHeader(http.StatusNoContent)
		default:
			accept = r.Header.Get("Accept")
			w.Header().Set("ETag", `"3"`)
			_, _ = io.WriteString(w, event)
		}
	}
	c := f.calendars(tr, "cal.example.com")
	got := map[string]Card{}
	home := "https://" + at
	if err := c.Cards(context.Background(), home, []string{home + "a.ics", home + "b.ics"}, func(x Card) error { got[x.URL] = x; return nil }); err != nil {
		t.Fatal(err)
	}
	if a := got[home+"a.ics"]; string(a.Raw) != strings.ReplaceAll(event, "\n", "\r\n") || a.ETag != `"1"` {
		t.Errorf("%+v", a)
	}
	b := got[home+"b.ics"]
	if string(b.Raw) != event || b.ETag != `"3"` || accept != "text/calendar" {
		t.Errorf("%+v, Accept %q", b, accept)
	}
	if _, err := c.Save(context.Background(), b, []byte(event)); err != nil || sent != `text/calendar; charset=utf-8 "3"` {
		t.Errorf("%v, %q", err, sent)
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Book is one address book on the server.
type Book struct {
	// URL is the whole address, host included, as the server wrote its path.
	URL string
	// Name may be "".
	Name string
	// ReadOnly: the server said the user may not write to it. A server that
	// says nothing is taken to allow it, and a refused write says so later.
	ReadOnly bool
	// Color is "#rrggbb", or "". Only calendars have one.
	Color string
}

// Discovery is what a server offers a user.
type Discovery struct {
	// Home is where the address books live.
	Home  string
	Books []Book
}

// Discover finds the user's address books from a host name or an address in any
// of the forms providers publish (RFC 6764): the address itself, the domain's
// DNS records, then /.well-known/carddav. A refused password, a host to agree to
// and a private address end it at once: another place to look would only hide
// what the user has to act on.
//
// The server decides how many homes and books it names, so both are bounded in
// all, and so is the time.
func (c *Client) Discover(ctx context.Context) (Discovery, error) {
	ctx, cancel := context.WithTimeout(ctx, discoverTimeout)
	defer cancel()
	// The last thing that went wrong while reaching a place, told only when no
	// place worked.
	var failed error
	if c.tokens != nil {
		d, err := c.discoverAt(ctx, c.server)
		if errors.Is(err, ErrNotFound) || err == nil && len(d.Books) == 0 {
			d, err = c.googleBooks(ctx)
		}
		return d, c.denied(err)
	}
	for _, find := range []func(context.Context) *url.URL{c.typedPath, c.fromDNS, c.wellKnown, c.root} {
		u := find(ctx)
		if u == nil {
			continue
		}
		d, err := c.discoverAt(ctx, u)
		if err == nil {
			return d, nil
		}
		if stops(err) {
			return Discovery{}, err
		}
		if !errors.Is(err, ErrNotFound) {
			failed = err
		}
	}
	if failed != nil {
		return Discovery{}, failed
	}
	return Discovery{}, ErrNotFound
}

var errTooManyBooks = fmt.Errorf("%w: more than %d address books", ErrResponse, maxBooks)

func stops(err error) bool {
	var host *HostError
	return errors.As(err, &host) || errors.Is(err, ErrPassword) || errors.Is(err, ErrAuthMethod) || errors.Is(err, ErrNotAllowed) ||
		errors.Is(err, ErrPrivateAddress) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (c *Client) typedPath(context.Context) *url.URL {
	if c.server.Path == "/" {
		return nil
	}
	return c.server
}

func (c *Client) at(path string) *url.URL {
	return &url.URL{Scheme: "https", Host: c.server.Host, Path: path}
}

func (c *Client) wellKnown(context.Context) *url.URL { return c.at(c.kind.wellKnown) }
func (c *Client) root(context.Context) *url.URL      { return c.at("/") }

// fromDNS reads the domain's _carddavs or _caldavs records. A typed port means the user
// named the service itself. No record is the ordinary case.
func (c *Client) fromDNS(ctx context.Context) *url.URL {
	host := c.server.Hostname()
	if c.server.Port() != "" || net.ParseIP(host) != nil {
		return nil
	}
	_, srvs, err := c.t.dns.LookupSRV(ctx, c.kind.service, "tcp", host)
	if err != nil || len(srvs) == 0 {
		return nil
	}
	target := canonicalHost(srvs[0].Target) // sorted by priority
	if target == "" {
		return nil // "." means the service is not offered (RFC 2782)
	}
	u := &url.URL{Scheme: "https", Host: target, Path: c.kind.wellKnown}
	if srvs[0].Port != 443 {
		u.Host = net.JoinHostPort(target, strconv.Itoa(int(srvs[0].Port)))
	}
	txts, _ := c.t.dns.LookupTXT(ctx, "_"+c.kind.service+"._tcp."+host)
	for _, txt := range txts {
		if p, ok := strings.CutPrefix(txt, "path="); ok && strings.HasPrefix(p, "/") {
			u.Path = p
		}
	}
	return u
}

// discoverAt looks for the home set at u, through the user's principal when u
// itself does not name it. u may also be an address book.
func (c *Client) discoverAt(ctx context.Context, u *url.URL) (Discovery, error) {
	ms, at, err := c.propfind(ctx, u, "0", c.kind.find)
	if err != nil {
		return Discovery{}, err
	}
	homes, principal, isBook := c.places(ms)
	if len(homes) == 0 && !isBook && principal != "" {
		p, err := at.Parse(principal)
		if err != nil {
			return Discovery{}, fmt.Errorf("%w: a principal that is not an address", ErrResponse)
		}
		if ms, at, err = c.propfind(ctx, p, "0", c.kind.find); err != nil {
			return Discovery{}, err
		}
		homes, _, _ = c.places(ms)
	}
	if isBook && len(homes) == 0 {
		books, err := c.books(ctx, at, "0")
		return Discovery{Home: at.String(), Books: books}, err
	}
	if len(homes) > maxHomes {
		return Discovery{}, fmt.Errorf("%w: more than %d places with address books", ErrResponse, maxHomes)
	}
	var d Discovery
	seen := map[string]bool{}
	for _, h := range homes {
		home, err := at.Parse(h)
		if err != nil {
			return Discovery{}, fmt.Errorf("%w: a home that is not an address", ErrResponse)
		}
		if seen[home.String()] {
			continue
		}
		seen[home.String()] = true
		books, err := c.books(ctx, home, "1")
		if err != nil {
			return Discovery{}, err
		}
		if d.Home == "" {
			d.Home = home.String()
		}
		if d.Books = append(d.Books, books...); len(d.Books) > maxBooks {
			return Discovery{}, errTooManyBooks
		}
	}
	if d.Home == "" {
		return Discovery{}, ErrNotFound
	}
	return d, nil
}

func (c *Client) places(ms *multistatus) (homes []string, principal string, isBook bool) {
	for _, r := range ms.Responses {
		p := r.ok()
		for _, h := range c.kind.homes(p) {
			if h = strings.TrimSpace(h); h != "" {
				homes = append(homes, h)
			}
		}
		if principal == "" && len(p.Principal.List) > 0 {
			principal = strings.TrimSpace(p.Principal.List[0])
		}
		isBook = isBook || c.kind.is(p)
	}
	return homes, principal, isBook
}

// books lists the address books at u: itself at depth 0, inside it at depth 1.
func (c *Client) books(ctx context.Context, u *url.URL, depth string) ([]Book, error) {
	ms, at, err := c.propfind(ctx, u, depth, c.kind.list)
	if err != nil {
		return nil, err
	}
	var out []Book
	for _, r := range ms.Responses {
		p := r.ok()
		if !c.kind.is(p) {
			continue
		}
		b, err := at.Parse(strings.TrimSpace(r.Href))
		if err != nil || b.Scheme != "https" || b.User != nil || !asciiHost(b) {
			return nil, fmt.Errorf("%w: an address book that is not an address", ErrResponse)
		}
		// Asked about now, while the user is here, not at the first sync.
		if !c.mayContact(b) {
			return nil, &HostError{Host: hostLabel(b)}
		}
		if len(out) == maxBooks {
			return nil, errTooManyBooks
		}
		out = append(out, Book{URL: b.String(), Name: strings.TrimSpace(p.DisplayName), ReadOnly: p.readOnly(), Color: p.color()})
	}
	return out, nil
}

func (c *Client) propfind(ctx context.Context, u *url.URL, depth, body string) (*multistatus, *url.URL, error) {
	return c.multistatus(ctx, "PROPFIND", u, depth, body)
}

// multistatus sends one request whose answer is a 207, and returns with it the
// URL that its hrefs are relative to.
func (c *Client) multistatus(ctx context.Context, method string, u *url.URL, depth, body string) (*multistatus, *url.URL, error) {
	resp, err := c.do(ctx, method, u, map[string]string{"Depth": depth, "Content-Type": contentTypeXML}, []byte(body))
	if err != nil {
		return nil, nil, err
	}
	switch resp.status {
	case http.StatusMultiStatus:
	case http.StatusNotFound, http.StatusGone, http.StatusMethodNotAllowed, http.StatusNotImplemented, http.StatusOK:
		// 200 is a web page: not an address of this protocol.
		return nil, nil, ErrNotFound
	default:
		return nil, nil, &StatusError{Method: method, Status: resp.status}
	}
	var ms multistatus
	if err := xml.Unmarshal(resp.body, &ms); err != nil {
		// The parser's message can quote the answer; it stays out.
		return nil, nil, ErrResponse
	}
	return &ms, resp.url, nil
}

type multistatus struct {
	XMLName   xml.Name      `xml:"DAV: multistatus"`
	Responses []davResponse `xml:"DAV: response"`
	SyncToken string        `xml:"DAV: sync-token"`
}

type davResponse struct {
	Href string `xml:"DAV: href"`
	// Status is for the whole resource, in place of propstat.
	Status   string `xml:"DAV: status"`
	Propstat []struct {
		Status string  `xml:"DAV: status"`
		Prop   davProp `xml:"DAV: prop"`
	} `xml:"DAV: propstat"`
}

// ok is the properties the server answered with 200.
func (r davResponse) ok() davProp {
	for _, ps := range r.Propstat {
		if statusCode(ps.Status) == http.StatusOK {
			return ps.Prop
		}
	}
	return davProp{}
}

// statusCode reads "HTTP/1.1 404 Not Found"; 0 when there is none.
func statusCode(line string) int {
	if f := strings.Fields(line); len(f) >= 2 {
		n, _ := strconv.Atoi(f[1])
		return n
	}
	return 0
}

type hrefs struct {
	List []string `xml:"DAV: href"`
}

type davProp struct {
	DisplayName string `xml:"DAV: displayname"`
	// Nested rather than "a>b": that form gives both elements one namespace,
	// and a home set's href is in another.
	Principal       hrefs  `xml:"DAV: current-user-principal"`
	HomeSet         hrefs  `xml:"urn:ietf:params:xml:ns:carddav addressbook-home-set"`
	CalendarHomeSet hrefs  `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	ETag            string `xml:"DAV: getetag"`
	// AddressData is a card, with its line ends as XML leaves them.
	AddressData string `xml:"urn:ietf:params:xml:ns:carddav address-data"`
	// CalendarData is the same for an event.
	CalendarData string `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	Color        string `xml:"http://apple.com/ns/ical/ calendar-color"`
	Components   *struct {
		List []struct {
			Name string `xml:"name,attr"`
		} `xml:"urn:ietf:params:xml:ns:caldav comp"`
	} `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
	Type struct {
		Collection  *struct{} `xml:"DAV: collection"`
		AddressBook *struct{} `xml:"urn:ietf:params:xml:ns:carddav addressbook"`
		Calendar    *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	} `xml:"DAV: resourcetype"`
	Privileges *struct {
		List []struct {
			Names []struct{ XMLName xml.Name } `xml:",any"`
		} `xml:"DAV: privilege"`
	} `xml:"DAV: current-user-privilege-set"`
}

func (p davProp) readOnly() bool {
	if p.Privileges == nil {
		return false
	}
	for _, pr := range p.Privileges.List {
		for _, n := range pr.Names {
			switch n.XMLName.Local {
			case "all", "write", "write-content", "bind":
				return false
			}
		}
	}
	return true
}

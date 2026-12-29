// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// MaxCards is the most cards one address book may hold (ADR-066 §6).
	MaxCards = 10_000
	// maxPages bounds a server that never finishes its answer.
	maxPages = 500
	// cardsPerRequest keeps an answer of ordinary cards well under maxResponse.
	cardsPerRequest = 50
	// The count of cards bounds a listing's memory only while each is small, and
	// a server names them: these are far over any real one.
	maxHref  = 2000
	maxETag  = 1000
	maxToken = 4000
	// changesTimeout bounds a server that answers every page slowly.
	changesTimeout = 10 * time.Minute
)

var (
	// ErrTooManyCards: the book is over the limit. Nothing of it is returned.
	ErrTooManyCards = fmt.Errorf("carddav: the address book has more than %d cards", MaxCards)
	errOverlong     = fmt.Errorf("%w: an address, ETag or token that is far too long", ErrResponse)
	// errCardMissing: the server left a card out of its answer, or sent it empty.
	errCardMissing = fmt.Errorf("%w: a card with nothing in it", ErrResponse)
)

// Ref is a card in a listing.
type Ref struct {
	// URL is the whole address, host included, as the server wrote its path.
	URL string
	// ETag is as sent, weak mark and quotes included. "" means the server gave
	// none, so nothing can be said about whether the card changed.
	ETag string
}

// Changes is what a server says about a book.
type Changes struct {
	// Cards are all the cards when Complete, and otherwise those added or changed.
	Cards []Ref
	// Gone are the cards the server named as deleted.
	Gone []string
	// Token asks for what changed after this. "" when the server has none: the
	// next pass lists everything again.
	Token string
	// Complete: this is the whole book, so a card that is not here may be gone.
	// Never set for an answer the server cut short.
	Complete bool
}

// Changes lists what changed in a book since token, or the whole book when token
// is "", when the server no longer knows it, or when it keeps no history. A card
// named in Gone or missing from a complete listing is only a candidate for
// deletion: Card has the last word (ADR-066 §4).
func (c *Client) Changes(ctx context.Context, book, token string) (Changes, error) {
	ctx, cancel := context.WithTimeout(ctx, changesTimeout)
	defer cancel()
	u, err := c.address(book)
	if err != nil {
		return Changes{}, err
	}
	for {
		ch, err := c.collect(ctx, u, token)
		if err == nil || !refused(err) {
			return ch, err
		}
		if token == "" {
			break
		}
		// Servers disagree on how to say "I no longer know that token", so any
		// refusal means it. The cost of being wrong is one full listing.
		token = ""
	}
	ch, err := c.list(ctx, u)
	return ch, c.denied(err)
}

// refused reports whether the server turned down this kind of request, so that
// another kind may work. Being busy or broken is not that.
func refused(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return errors.Is(err, ErrNotFound)
	}
	switch se.Status {
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	case http.StatusInternalServerError, http.StatusNotImplemented:
		return true
	}
	return se.Status >= 400 && se.Status < 500
}

// collect runs sync-collection (RFC 6578) to its end.
func (c *Client) collect(ctx context.Context, u *url.URL, token string) (Changes, error) {
	found := newListing()
	since := token
	for range maxPages {
		body := `<?xml version="1.0" encoding="utf-8"?>
<sync-collection xmlns="DAV:"><sync-token>` + escape(since) + `</sync-token><sync-level>1</sync-level><prop><getetag/><resourcetype/></prop></sync-collection>`
		ms, at, err := c.about(ctx, "REPORT", u, "0", body)
		if err != nil {
			return Changes{}, err
		}
		if err := found.add(ms, at); err != nil {
			return Changes{}, err
		}
		next := strings.Clone(strings.TrimSpace(ms.SyncToken)) // not the spaces around it
		if len(next) > maxToken {
			return Changes{}, errOverlong
		}
		if !found.cut {
			return found.changes(next, token == ""), nil
		}
		// 507 on the book itself: there is more, after the token given with it.
		if next == "" || next == since {
			return Changes{}, fmt.Errorf("%w: a listing cut short with no way on", ErrResponse)
		}
		since = next
	}
	return Changes{}, fmt.Errorf("%w: a listing that does not end", ErrResponse)
}

// about is multistatus for one address book. A redirect may lead to another host
// the password may go to, but only to the same path there: one to the server's
// root or to another book would make every card in it look like one of ours.
func (c *Client) about(ctx context.Context, method string, book *url.URL, depth, body string) (*multistatus, *url.URL, error) {
	ms, at, err := c.multistatus(ctx, method, book, depth, body)
	if err == nil && strings.TrimSuffix(at.Path, "/") != strings.TrimSuffix(book.Path, "/") {
		return nil, nil, fmt.Errorf("%w: the address book has moved", ErrResponse)
	}
	return ms, at, err
}

// list reads the whole book with PROPFIND, for a server without sync-collection.
func (c *Client) list(ctx context.Context, u *url.URL) (Changes, error) {
	const body = `<?xml version="1.0" encoding="utf-8"?>
<propfind xmlns="DAV:"><prop><getetag/><resourcetype/></prop></propfind>`
	ms, at, err := c.about(ctx, "PROPFIND", u, "1", body)
	if err != nil {
		return Changes{}, err
	}
	found := newListing()
	if err := found.add(ms, at); err != nil {
		return Changes{}, err
	}
	// A depth 1 answer names the book itself. One that does not is not a listing
	// of it, and an empty one would otherwise read as an emptied book.
	return found.changes("", found.self && !found.cut), nil
}

// listing gathers pages. A card named twice counts as it was named last.
type listing struct {
	order []string
	cards map[string]listed
	// self: the book itself was in the answer. cut: the last page was cut short.
	self, cut bool
}

type listed struct {
	etag string
	gone bool
}

func newListing() *listing { return &listing{cards: map[string]listed{}} }

func (l *listing) add(ms *multistatus, book *url.URL) error {
	l.cut = false
	for _, r := range ms.Responses {
		status := statusCode(r.Status)
		u, err := member(book, r.Href)
		if err != nil {
			return err
		}
		if u == nil {
			l.self = true
			l.cut = l.cut || status == http.StatusInsufficientStorage
			continue
		}
		p := r.ok()
		if p.Type.Collection != nil {
			continue
		}
		// Any other status is a card that is there and could not be described: it
		// is listed without an ETag, so it is asked for by itself.
		key, etag := u.String(), strings.TrimSpace(p.ETag)
		if len(key) > maxHref || len(etag) > maxETag {
			return errOverlong
		}
		if _, ok := l.cards[key]; !ok {
			if len(l.order) == MaxCards {
				return ErrTooManyCards
			}
			l.order = append(l.order, key)
		}
		l.cards[key] = listed{etag: strings.Clone(etag), gone: isGone(status)}
	}
	return nil
}

func (l *listing) changes(token string, complete bool) Changes {
	ch := Changes{Token: token, Complete: complete}
	for _, u := range l.order {
		if c := l.cards[u]; c.gone {
			ch.Gone = append(ch.Gone, u)
		} else {
			ch.Cards = append(ch.Cards, Ref{URL: u, ETag: c.etag})
		}
	}
	return ch
}

func isGone(status int) bool { return status == http.StatusNotFound || status == http.StatusGone }

// address checks a stored URL, which came from a server, before it is used.
func (c *Client) address(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !asciiHost(u) {
		return nil, fmt.Errorf("%w: not an address", ErrResponse)
	}
	return u, nil
}

// member resolves an href in an answer about book: nil for the book itself, and
// an error for anything outside it. A server that could name any address as a
// card could later have us change or delete something else there.
func member(book *url.URL, href string) (*url.URL, error) {
	outside := fmt.Errorf("%w: a card outside its address book", ErrResponse)
	if href = strings.TrimSpace(href); href == "" {
		return nil, outside
	}
	u, err := book.Parse(href)
	if err != nil || u.Scheme != "https" || u.User != nil || !asciiHost(u) || hostLabel(u) != hostLabel(book) {
		return nil, outside
	}
	// Decoded, since servers differ in what they escape. Parse removed plain dot
	// segments; an escaped one is left, and no card needs it.
	dir := strings.TrimSuffix(book.Path, "/")
	if strings.TrimSuffix(u.Path, "/") == dir {
		return nil, nil
	}
	name, ok := strings.CutPrefix(u.Path, dir+"/")
	if !ok || strings.Contains("/"+name+"/", "/../") {
		return nil, outside
	}
	return u, nil
}

// Card is one card as fetched. Exactly one of Raw, Gone and Err says what
// happened to it.
type Card struct {
	// URL is the address it was asked for by.
	URL string
	// ETag belongs to Raw. "" when the server gave none.
	ETag string
	Raw  []byte
	// Gone: asked for this card alone, the server said it does not exist.
	Gone bool
	// Err: the server has a problem with this card only.
	Err error
}

// Card fetches one card with a request of its own, so Raw is every byte the
// server stores. The error is about the server or the connection; trouble with
// the card alone is in the Card.
func (c *Client) Card(ctx context.Context, card string) (Card, error) {
	out := Card{URL: card}
	u, err := c.address(card)
	if err != nil {
		return out, err
	}
	// Uncompressed: some servers give a compressed answer an ETag of its own,
	// which If-Match would then not accept.
	resp, err := c.do(ctx, http.MethodGet, u, map[string]string{"Accept": "text/vcard", "Accept-Encoding": "identity"}, nil)
	switch {
	case errors.Is(err, ErrResponse):
		out.Err = err // too large, or cut off
		return out, nil
	case err != nil:
		return out, err
	case isGone(resp.status):
		out.Gone = true
		return out, nil
	case resp.status != http.StatusOK:
		se := &StatusError{Method: http.MethodGet, Status: resp.status}
		if !refused(se) {
			return out, se
		}
		out.Err = se
		return out, nil
	}
	// A sign-in or error page sent with 200 must not be stored over a card.
	if t, _, _ := mime.ParseMediaType(resp.header.Get("Content-Type")); t == "text/html" {
		out.Err = fmt.Errorf("%w: a web page in place of a card", ErrResponse)
		return out, nil
	}
	if len(bytes.TrimSpace(resp.body)) == 0 {
		out.Err = errCardMissing
		return out, nil
	}
	out.Raw, out.ETag = resp.body, strings.TrimSpace(resp.header.Get("ETag"))
	return out, nil
}

// Cards fetches cards of a book, many to a request where the server allows it,
// and calls each once per URL, in the order given. An error from each ends it.
//
// Whatever a shared answer leaves out, refuses or garbles is asked for by
// itself, so one bad card costs a request and not its neighbors.
//
// XML carries no bare carriage return, so a card from a shared answer has its
// line ends put back as CRLF, which is what a vCard has. Use Card before editing
// one: only that is byte for byte.
func (c *Client) Cards(ctx context.Context, book string, urls []string, each func(Card) error) error {
	u, err := c.address(book)
	if err != nil {
		return err
	}
	together := true
	for len(urls) > 0 {
		n := min(cardsPerRequest, len(urls))
		batch := urls[:n]
		urls = urls[n:]
		var got map[string]Card
		if together && n > 1 {
			got, err = c.multiget(ctx, u, batch)
			switch {
			case err == nil, errors.Is(err, ErrResponse):
			case refused(err):
				together = false
			default:
				return err
			}
		}
		for _, raw := range batch {
			card, ok := got[pathKey(raw)]
			if card.URL = raw; !ok {
				if card, err = c.Card(ctx, raw); err != nil {
					return err
				}
			}
			if err := each(card); err != nil {
				return err
			}
		}
	}
	return nil
}

// multiget returns the cards the server gave in full, by pathKey.
func (c *Client) multiget(ctx context.Context, book *url.URL, urls []string) (map[string]Card, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>
<C:addressbook-multiget xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav"><prop><getetag/><C:address-data/></prop>`)
	for _, raw := range urls {
		u, err := c.address(raw)
		if err != nil {
			return nil, err
		}
		b.WriteString("<href>" + escape(u.EscapedPath()) + "</href>")
	}
	b.WriteString("</C:addressbook-multiget>")
	ms, at, err := c.about(ctx, "REPORT", book, "1", b.String())
	if err != nil {
		return nil, err
	}
	got := map[string]Card{}
	for _, r := range ms.Responses {
		p := r.ok()
		if strings.TrimSpace(p.AddressData) == "" {
			continue
		}
		u, err := member(at, r.Href)
		if err != nil || u == nil {
			continue
		}
		raw := strings.ReplaceAll(strings.ReplaceAll(p.AddressData, "\r\n", "\n"), "\n", "\r\n")
		got[pathKey(u.String())] = Card{ETag: strings.TrimSpace(p.ETag), Raw: []byte(raw)}
	}
	return got, nil
}

// pathKey matches an address we sent with the server's spelling of it: servers
// differ in what they escape.
func pathKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Path
}

func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a Builder does not fail
	return b.String()
}

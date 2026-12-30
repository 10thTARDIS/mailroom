// SPDX-License-Identifier: AGPL-3.0-only

package carddav

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mailroom/internal/egress"
)

const (
	// maxFeed is the most a subscription link may answer with. It is the whole calendar.
	maxFeed     = 32 << 20
	feedTimeout = 2 * time.Minute
	maxMark     = 1000
)

var (
	// ErrLink: what the user typed is not a usable subscription link.
	ErrLink = errors.New("carddav: a subscription link must begin with https:// or webcal://")
	// ErrLinkRefused: the link does not work, or no longer.
	ErrLinkRefused = errors.New("carddav: the server does not know the subscription link")
	// ErrFeedTooLarge: the answer is larger than Mailroom reads.
	ErrFeedTooLarge = fmt.Errorf("carddav: the calendar is larger than %d MB", maxFeed>>20)
)

// ParseLink reads a subscription link as typed. Whoever has it can read the calendar, so it is a
// secret: only Host may be shown, and no error here holds more.
func ParseLink(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxServerURL {
		return nil, ErrLink
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return nil, ErrLink
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "webcal", "webcals": // webcal says which program opens it, and nothing of how
		u.Scheme = "https"
	default:
		return nil, ErrLink
	}
	u.Fragment = ""
	if !asciiHost(u) {
		return nil, ErrLink
	}
	return u, nil
}

// LinkHost is what may be shown of a link.
func LinkHost(u *url.URL) string { return hostLabel(u) }

// Feed is what a link answered.
type Feed struct {
	Body []byte
	// Mark asks the server whether anything changed since. "" when it gave none.
	Mark string
	// Unchanged: nothing did, and there is no Body.
	Unchanged bool
}

// ReadLink fetches a link. No password goes along, so a redirect may lead to any https server
// that the operator's rules allow.
func (t *Transport) ReadLink(ctx context.Context, link, mark string) (Feed, error) {
	u, err := ParseLink(link)
	if err != nil {
		return Feed{}, err
	}
	for range maxRedirects + 1 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return Feed{}, ErrLink
		}
		req.Header.Set("Accept", "text/calendar, */*;q=0.1")
		if kind, value, ok := strings.Cut(mark, ":"); ok && kind == "etag" {
			req.Header.Set("If-None-Match", value)
		} else if ok {
			req.Header.Set("If-Modified-Since", value)
		}
		resp, err := t.feeds(u.Hostname()).Do(req)
		if err != nil {
			return Feed{}, linkError(u, err)
		}
		body, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
			next, err := u.Parse(resp.Header.Get("Location"))
			if err != nil || resp.Header.Get("Location") == "" {
				return Feed{}, ErrRedirects
			}
			if next.Scheme != "https" || next.User != nil {
				return Feed{}, ErrInsecure
			}
			if !asciiHost(next) {
				return Feed{}, ErrRedirects
			}
			u = next
			continue
		case http.StatusNotModified:
			if mark == "" {
				return Feed{}, fmt.Errorf("%w: unchanged, since nothing", ErrResponse)
			}
			return Feed{Mark: mark, Unchanged: true}, nil
		case http.StatusOK:
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
			return Feed{}, ErrLinkRefused
		default:
			return Feed{}, &StatusError{Method: http.MethodGet, Status: resp.StatusCode}
		}
		if errors.Is(rerr, egress.ErrTooLarge) {
			return Feed{}, ErrFeedTooLarge
		}
		if rerr != nil {
			return Feed{}, fmt.Errorf("%w: cut off", ErrResponse)
		}
		return Feed{Body: body, Mark: feedMark(resp.Header)}, nil
	}
	return Feed{}, ErrRedirects
}

func feedMark(h http.Header) string {
	for _, m := range []string{"etag:" + strings.TrimSpace(h.Get("ETag")), "date:" + strings.TrimSpace(h.Get("Last-Modified"))} {
		if _, value, _ := strings.Cut(m, ":"); value != "" && len(m) <= maxMark {
			return m
		}
	}
	return ""
}

// linkError is err without the link, which an error of net/http has in it.
func linkError(u *url.URL, err error) error {
	if errors.Is(err, egress.ErrBlockedAddress) {
		return fmt.Errorf("%w (%s)", ErrPrivateAddress, hostLabel(u))
	}
	for ue := (*url.Error)(nil); errors.As(err, &ue); {
		err = ue.Err
	}
	if strings.Contains(err.Error(), "://") {
		return fmt.Errorf("carddav: reach %s: %w", hostLabel(u), ErrResponse)
	}
	return fmt.Errorf("carddav: reach %s: %w", hostLabel(u), err)
}

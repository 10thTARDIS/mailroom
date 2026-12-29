// SPDX-License-Identifier: AGPL-3.0-only

package oauthserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"

	"mailroom/internal/egress"
)

// CheckApp looks at everything that ADR-061 section 2 asks of somebody who publishes a
// Mailroom app: the document, as the server reads it, and what a phone and a browser
// find on its host. It is for `mailroom-admin app-client-check` (#288). The server itself
// looks at the document only.

// AppFinding is one thing that was looked at.
type AppFinding struct {
	OK   bool
	Text string
}

// AppCheck is what was found. Pin is empty when the document is not accepted.
type AppCheck struct {
	Name     string
	Pin      string
	Findings []AppFinding
}

// OK reports whether nothing was wrong.
func (c AppCheck) OK() bool {
	return !slices.ContainsFunc(c.Findings, func(f AppFinding) bool { return !f.OK })
}

func (c *AppCheck) say(ok bool, format string, args ...any) {
	c.Findings = append(c.Findings, AppFinding{ok, fmt.Sprintf(format, args...)})
}

const (
	appCheckBytes = 256 << 10
	// AppCheckCode is the code in the redirect address that the check asks for, so that
	// it can be looked for in the web server's log.
	AppCheckCode = "mailroom-check"
)

// NewAppCheckClient is the client of the check. It reaches the same addresses as the
// server does when it reads a document, and follows no redirect either.
func NewAppCheckClient(allowPrivate bool) *egress.Client {
	p := egress.Policy{Timeout: cimdTimeout, MaxBytes: appCheckBytes, MaxRedirects: -1}
	if allowPrivate {
		p.Exempt = privateOK
	}
	return egress.New(p)
}

// CheckApp checks the app whose document is at id. allowCustom is whether the operator
// lets it use a scheme of its own (MAILROOM_APP_CLIENTS_ALLOW_CUSTOM_SCHEME).
func CheckApp(ctx context.Context, client Doer, id string, allowCustom bool) AppCheck {
	var c AppCheck
	body, _, err := fetchClientDocument(ctx, client, cimdTimeout, id)
	var d appDocument
	if err == nil {
		d, err = parseAppDocument(id, body, allowCustom)
	}
	if err != nil {
		c.say(false, "the document is refused: %v", err)
		return c
	}
	c.Name, c.Pin = d.Name, RedirectsPin(d.RedirectURIs)
	c.say(true, "the document is accepted")
	doc, _ := url.Parse(id)
	var paths []string
	for _, r := range d.RedirectURIs {
		u, err := url.Parse(r)
		if err != nil || u.Scheme != "https" {
			c.say(true, "%s opens the app without a web page", r)
			continue
		}
		c.landingPage(ctx, client, u)
		paths = append(paths, u.Path)
	}
	if len(paths) > 0 {
		c.associations(ctx, client, doc, paths)
	}
	return c
}

func get(ctx context.Context, client Doer, u string) (status int, header http.Header, body []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, cimdTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err = io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, body, err
}

func mediaType(h http.Header) string {
	mt, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	return mt
}

// landingPage checks what a browser shows when the phone did not hand the address to
// the app. Its address then has a sign-in code in it.
func (c *AppCheck) landingPage(ctx context.Context, client Doer, u *url.URL) {
	name := u.String()
	asked := *u
	q := asked.Query()
	q.Set("code", AppCheckCode)
	q.Set("state", AppCheckCode)
	asked.RawQuery = q.Encode()
	status, header, body, err := get(ctx, client, asked.String())
	switch {
	case err != nil:
		c.say(false, "%s can't be read: %v", name, err)
		return
	case status >= 300 && status < 400:
		c.say(false, "%s sends the browser on, and the sign-in code may go with it (status %d)", name, status)
		return
	case status != http.StatusOK || mediaType(header) != "text/html":
		c.say(false, "%s is not a web page (status %d, %q)", name, status, mediaType(header))
		return
	}
	if p := referrerPolicy(strings.Join(header.Values("Referrer-Policy"), ",")); p == "no-referrer" {
		c.say(true, "%s sends Referrer-Policy: no-referrer", name)
	} else {
		c.say(false, "%s must send Referrer-Policy: no-referrer, and sends %q", name, p)
	}
	p := readPage(u, body)
	for _, s := range p.sameHostScripts {
		status, _, js, err := get(ctx, client, s)
		if err != nil || status != http.StatusOK {
			c.say(false, "%s loads a script that can't be read: %s", name, s)
			continue
		}
		p.script(u, string(js))
	}
	slices.Sort(p.foreign)
	p.foreign = slices.Compact(p.foreign)
	if len(p.foreign) == 0 {
		c.say(true, "%s uses nothing from another host", name)
	}
	for _, f := range p.foreign {
		c.say(false, "%s uses something from another host: %s", name, f)
	}
	if p.policy != "" && p.policy != "no-referrer" {
		c.say(false, "%s sets another referrer policy inside the page: %q", name, p.policy)
	}
	if p.clearsQuery {
		c.say(true, "%s has a script that changes the address (whether it removes the code was not run)", name)
	} else {
		c.say(false, "%s has no script that removes the part after the ? from the address bar", name)
	}
}

// referrerPolicy is the policy that counts: the last one a browser knows.
func referrerPolicy(header string) string {
	out := ""
	for _, p := range strings.Split(header, ",") {
		switch p = strings.ToLower(strings.TrimSpace(p)); p {
		case "no-referrer", "no-referrer-when-downgrade", "origin", "origin-when-cross-origin",
			"same-origin", "strict-origin", "strict-origin-when-cross-origin", "unsafe-url":
			out = p
		}
	}
	return out
}

type page struct {
	foreign, sameHostScripts []string
	policy                   string
	clearsQuery              bool
}

var (
	// An address with a host, in a script or a style.
	hostInText = regexp.MustCompile(`(?i)(?:\b(?:https?|wss?):)?//[a-z0-9_-]+(?:\.[a-z0-9_-]+)+(?::\d+)?`)
	cssAddress = regexp.MustCompile(`(?i)(?:url\(\s*|@import\s+)["']?([^"')\s;]+)`)
	comments   = regexp.MustCompile(`(?s:/\*.*?\*/)|(?m:^\s*//.*$)`)
)

// loads are the attributes through which a page loads something or sends the person on.
// The link of an <a> is not one: it is followed only when somebody presses it, and the
// policy keeps the address of this page out of it.
var loads = map[string]bool{"src": true, "srcset": true, "imagesrcset": true, "data": true, "poster": true, "action": true,
	"formaction": true, "background": true, "manifest": true, "xlink:href": true, "ping": true}

func readPage(at *url.URL, body []byte) *page {
	p, base := &page{}, at
	z := html.NewTokenizer(bytes.NewReader(body))
	in := ""
	for {
		switch z.Next() {
		case html.ErrorToken:
			return p
		case html.TextToken:
			switch in {
			case "script":
				p.script(at, string(z.Raw()))
			case "style":
				p.style(at, base, string(z.Raw()))
			}
		case html.EndTagToken:
			in = ""
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			in = t.Data
			attr := map[string]string{}
			for _, a := range t.Attr {
				attr[a.Key] = a.Val
			}
			if t.Data == "base" {
				if b, err := at.Parse(attr["href"]); err == nil {
					base = b
				}
				p.load(at, base, attr["href"])
			}
			if t.Data == "meta" {
				switch {
				case strings.EqualFold(attr["name"], "referrer"):
					p.policy = referrerPolicy(attr["content"])
				case strings.EqualFold(attr["http-equiv"], "refresh"):
					if _, to, ok := strings.Cut(attr["content"], "="); ok {
						p.load(at, base, strings.Trim(strings.TrimSpace(to), `"'`))
					}
				}
			}
			for k, v := range attr {
				switch {
				case k == "referrerpolicy" && !strings.EqualFold(v, "no-referrer"):
					p.policy = strings.ToLower(v)
				case k == "srcset" || k == "imagesrcset":
					for _, one := range strings.Split(v, ",") {
						if f := strings.Fields(one); len(f) > 0 {
							p.load(at, base, f[0])
						}
					}
				case k == "srcdoc":
					inner := readPage(at, []byte(v))
					p.foreign = append(p.foreign, inner.foreign...)
				case loads[k], k == "href" && (t.Data == "link" || t.Data == "image" || t.Data == "use"):
					p.load(at, base, v)
				case k == "style":
					p.style(at, base, v)
				case strings.HasPrefix(k, "on"):
					p.script(at, v)
				}
			}
			if src, ok := attr["src"]; ok && t.Data == "script" {
				if u, err := base.Parse(strings.TrimSpace(src)); err == nil && sameHost(at, u) {
					p.sameHostScripts = append(p.sameHostScripts, u.String())
				}
			}
		}
	}
}

func sameHost(at, u *url.URL) bool { return u.Scheme == "https" && strings.EqualFold(u.Host, at.Host) }

func (p *page) load(at, base *url.URL, address string) {
	address = strings.TrimSpace(address)
	if address == "" {
		return
	}
	u, err := base.Parse(address)
	switch {
	case err != nil:
		p.foreign = append(p.foreign, address)
	case u.Scheme == "data", sameHost(at, u):
	default:
		p.foreign = append(p.foreign, u.Scheme+"://"+u.Host)
	}
}

func (p *page) style(at, base *url.URL, css string) {
	for _, m := range cssAddress.FindAllStringSubmatch(css, -1) {
		p.load(at, base, m[1])
	}
}

func (p *page) script(at *url.URL, js string) {
	js = comments.ReplaceAllString(js, "")
	p.clearsQuery = p.clearsQuery || strings.Contains(js, "replaceState")
	for _, m := range hostInText.FindAllString(js, -1) {
		if u, err := at.Parse(m); err != nil || !strings.EqualFold(u.Host, at.Host) {
			p.foreign = append(p.foreign, m+" in a script")
		}
	}
}

// associations checks the files that let a phone hand the redirect addresses to the app.
// One of the two is enough, because each build has its own document.
func (c *AppCheck) associations(ctx context.Context, client Doer, doc *url.URL, paths []string) {
	there := 0
	for _, a := range []struct {
		name, path string
		read       func([]byte, []string) (string, error)
	}{
		{"Android", "/.well-known/assetlinks.json", readAssetLinks},
		{"iPhone", "/.well-known/apple-app-site-association", readAppleAssociation},
	} {
		u := url.URL{Scheme: "https", Host: doc.Host, Path: a.path}
		status, header, body, err := get(ctx, client, u.String())
		if err == nil && (status == http.StatusNotFound || status == http.StatusGone) {
			continue
		}
		there++
		if err == nil && status != http.StatusOK {
			err = fmt.Errorf("status %d, and phones follow no redirect", status)
		}
		if err == nil && mediaType(header) != "application/json" {
			err = fmt.Errorf("its type is %q and must be application/json", mediaType(header))
		}
		found := ""
		if err == nil {
			found, err = a.read(body, paths)
		}
		if err != nil {
			c.say(false, "%s: %s: %v", a.name, a.path, err)
			continue
		}
		c.say(true, "%s: %s names %s", a.name, a.path, found)
	}
	if there == 0 {
		c.say(false, "there is neither /.well-known/assetlinks.json (Android) nor /.well-known/apple-app-site-association (iPhone), so no phone hands the address to an app")
	}
}

var fingerprint = regexp.MustCompile(`^[0-9A-F]{2}(?::[0-9A-F]{2}){31}$`)

func readAssetLinks(body []byte, _ []string) (string, error) {
	var statements []struct {
		Relation []string `json:"relation"`
		Target   struct {
			Namespace    string   `json:"namespace"`
			Package      string   `json:"package_name"`
			Fingerprints []string `json:"sha256_cert_fingerprints"`
		} `json:"target"`
	}
	if json.Unmarshal(body, &statements) != nil {
		return "", errors.New("it is not the JSON Android expects")
	}
	var apps []string
	for _, s := range statements {
		if s.Target.Namespace != "android_app" || !slices.Contains(s.Relation, "delegate_permission/common.handle_all_urls") {
			continue
		}
		if s.Target.Package == "" || len(s.Target.Fingerprints) == 0 {
			return "", errors.New("an app has no package_name or no sha256_cert_fingerprints")
		}
		for _, f := range s.Target.Fingerprints {
			if !fingerprint.MatchString(f) {
				return "", fmt.Errorf("the fingerprint of %s is not 32 pairs of capital hexadecimal digits with colons between them", s.Target.Package)
			}
		}
		apps = append(apps, s.Target.Package)
	}
	if len(apps) == 0 {
		return "", errors.New("it lets no app handle addresses")
	}
	return strings.Join(apps, ", "), nil
}

var appleID = regexp.MustCompile(`^[A-Z0-9]{10}\.[A-Za-z0-9.-]+$`)

func readAppleAssociation(body []byte, paths []string) (string, error) {
	var f struct {
		Links struct {
			Details []struct {
				ID         string   `json:"appID"`
				IDs        []string `json:"appIDs"`
				Paths      []string `json:"paths"`
				Components []struct {
					Path    *string         `json:"/"`
					Query   json.RawMessage `json:"?"`
					Anchor  *string         `json:"#"`
					Exclude bool            `json:"exclude"`
				} `json:"components"`
			} `json:"details"`
		} `json:"applinks"`
	}
	if json.Unmarshal(body, &f) != nil {
		return "", errors.New("it is not the JSON Apple expects")
	}
	var apps []string
	open := map[string]bool{}
	for _, d := range f.Links.Details {
		ids := d.IDs
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
		for _, id := range ids {
			if !appleID.MatchString(id) {
				return "", fmt.Errorf("%q is not a team id, a dot and a bundle id", id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		apps = append(apps, ids...)
		for _, path := range paths {
			// The first rule that fits decides.
			for _, rule := range d.Components {
				if rule.Path != nil && !glob(*rule.Path, path) || len(rule.Query) > 0 || rule.Anchor != nil {
					continue
				}
				open[path] = open[path] || !rule.Exclude
				break
			}
			if len(d.Components) > 0 {
				continue
			}
			for _, rule := range d.Paths {
				not, isNot := strings.CutPrefix(rule, "NOT ")
				if glob(not, path) {
					open[path] = open[path] || !isNot
					break
				}
			}
		}
	}
	if len(apps) == 0 {
		return "", errors.New("it names no app")
	}
	for _, p := range paths {
		if !open[p] {
			return "", fmt.Errorf("no app may open %s", p)
		}
	}
	return strings.Join(apps, ", "), nil
}

// glob matches Apple's patterns: * is any text and ? one character.
func glob(pattern, s string) bool {
	var b strings.Builder
	b.WriteString(`(?s)^`)
	for _, r := range pattern {
		switch r {
		case '*':
			b.WriteString(`.*`)
		case '?':
			b.WriteString(`.`)
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	re, err := regexp.Compile(b.String() + `$`)
	return err == nil && re.MatchString(s)
}

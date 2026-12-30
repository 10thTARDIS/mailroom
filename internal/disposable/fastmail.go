// SPDX-License-Identifier: AGPL-3.0-only

package disposable

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// fastmail is Fastmail's Masked Email: https://www.fastmail.com/dev/
type fastmail struct{ api }

const (
	fastmailURN  = "https://www.fastmail.com/dev/maskedemail"
	fastmailHost = "api.fastmail.com"
)

type fastmailSession struct {
	APIURL  string            `json:"apiUrl"`
	Primary map[string]string `json:"primaryAccounts"`
}

func (s *fastmail) session(ctx context.Context) (path, account string, err error) {
	var got fastmailSession
	if err := s.call(ctx, http.MethodGet, "/jmap/session", nil, &got, http.StatusOK); err != nil {
		return "", "", err
	}
	account = got.Primary[fastmailURN]
	if account == "" {
		return "", "", ErrKey // the token was made without Masked Email
	}
	// The token goes to Fastmail's API host and nowhere else, whatever the session says.
	u, perr := url.Parse(got.APIURL)
	if perr != nil || u.Scheme != "https" || u.Host != fastmailHost {
		return "", "", ErrReach
	}
	return u.EscapedPath(), account, nil
}

func (s *fastmail) Check(ctx context.Context) error {
	_, _, err := s.session(ctx)
	return err
}

type fastmailSet struct {
	Created    map[string]struct{ ID, Email string } `json:"created"`
	Updated    map[string]json.RawMessage            `json:"updated"`
	NotCreated map[string]struct{ Type string }      `json:"notCreated"`
	NotUpdated map[string]struct{ Type string }      `json:"notUpdated"`
}

func (s *fastmail) set(ctx context.Context, args map[string]any) (fastmailSet, error) {
	path, account, err := s.session(ctx)
	if err != nil {
		return fastmailSet{}, err
	}
	args["accountId"] = account
	var got struct {
		MethodResponses [][]json.RawMessage `json:"methodResponses"`
	}
	in := map[string]any{"using": []string{"urn:ietf:params:jmap:core", fastmailURN},
		"methodCalls": []any{[]any{"MaskedEmail/set", args, "a"}}}
	if err := s.call(ctx, http.MethodPost, path, in, &got, http.StatusOK); err != nil {
		return fastmailSet{}, err
	}
	var name string
	var set fastmailSet
	if len(got.MethodResponses) != 1 || len(got.MethodResponses[0]) < 2 ||
		json.Unmarshal(got.MethodResponses[0][0], &name) != nil || name != "MaskedEmail/set" ||
		json.Unmarshal(got.MethodResponses[0][1], &set) != nil {
		return fastmailSet{}, ErrReach
	}
	return set, nil
}

func fastmailRefusal(kind string) error {
	switch kind {
	case "rateLimit":
		return ErrBusy
	case "notFound":
		return ErrGone
	case "overQuota", "forbidden":
		return ErrPlan
	default:
		return ErrRefused
	}
}

// Create makes it on, not "pending": Fastmail deletes a pending one after a day without mail.
func (s *fastmail) Create(ctx context.Context, r Request) (Address, error) {
	set, err := s.set(ctx, map[string]any{"create": map[string]any{
		"n": map[string]any{"state": "enabled", "description": r.Note}}})
	if err != nil {
		return Address{}, err
	}
	if no, refused := set.NotCreated["n"]; refused {
		return Address{}, fastmailRefusal(no.Type)
	}
	made := set.Created["n"]
	email := PlainAddress(made.Email)
	if made.ID == "" || email == "" {
		return Address{}, ErrReach
	}
	return Address{ID: made.ID, Email: email, CanSend: true}, nil
}

func (s *fastmail) state(ctx context.Context, a Address, state string) error {
	set, err := s.set(ctx, map[string]any{"update": map[string]any{a.ID: map[string]any{"state": state}}})
	if err != nil {
		return err
	}
	if no, refused := set.NotUpdated[a.ID]; refused {
		return fastmailRefusal(no.Type)
	}
	if _, done := set.Updated[a.ID]; !done {
		return ErrReach
	}
	return nil
}

func (s *fastmail) SetEnabled(ctx context.Context, a Address, on bool) error {
	if on {
		return s.state(ctx, a, "enabled")
	}
	return s.state(ctx, a, "disabled")
}

func (s *fastmail) Delete(ctx context.Context, a Address) error {
	return gone(s.state(ctx, a, "deleted"))
}

func (s *fastmail) Relay(context.Context, Address, string) (string, error) { return "", ErrNoRelay }

// SPDX-License-Identifier: AGPL-3.0-only

package search

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

// The web and phone apps search the mail they keep when the server can't be reached
// (packages/client-core/src/localSearch.ts), with a parser of their own. This holds the
// server's parser to the same queries and answers, so the same words can't come to mean
// one thing on a phone without a network and another with one.
//
// Typo tolerance is off, because a device has none.
func TestLocalSearchCases(t *testing.T) {
	const path = "../../packages/client-core/src/localSearch.cases.json"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	type address struct{ Name, Email string }
	type part struct{ Name, Type string }
	var file struct {
		Now      time.Time
		Labels   map[string]string
		Messages []struct {
			ID, Subject, DeliveredTo, ListID string
			ReceivedAt                       time.Time
			From, To, Cc                     []address
			Keywords, MailboxIDs, LabelIDs   map[string]bool
			Size                             int64
			Attachments                      []part
			HTMLBody                         []part
			BodyValues                       map[string]struct{ Value string }
			Unsubscribe                      *struct{}
		}
		Cases []struct {
			Q    string
			Want []string
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 100 || len(file.Messages) == 0 {
		t.Fatalf("%s has %d cases and %d messages", path, len(file.Cases), len(file.Messages))
	}

	labels := map[string]ulid.ULID{}
	byName := map[string]ulid.ULID{}
	for id, name := range file.Labels {
		labels[id] = ulid.Make()
		byName[strings.ToLower(name)] = labels[id]
	}
	b := NewMemoryBackend()
	names := map[ulid.ULID]string{}
	for _, m := range file.Messages {
		d := Document{
			ID: ulid.Make(), Subject: m.Subject, DeliveredTo: m.DeliveredTo, ListID: m.ListID,
			From: Address{Name: m.From[0].Name, Address: m.From[0].Email}, ReceivedAt: m.ReceivedAt,
			Size: m.Size, HasAttachment: len(m.Attachments) > 0, Unsubscribe: m.Unsubscribe != nil,
		}
		for _, a := range append(m.To, m.Cc...) {
			d.To = append(d.To, Address{Name: a.Name, Address: a.Email})
		}
		for _, a := range m.Attachments {
			d.Attachments = append(d.Attachments, Attachment{Filename: a.Name, ContentType: a.Type})
		}
		for k := range m.Keywords {
			d.Keywords = append(d.Keywords, k)
		}
		for l := range m.LabelIDs {
			d.LabelIDs = append(d.LabelIDs, labels[l])
		}
		d.Body = m.BodyValues["1"].Value
		if m.HTMLBody[0].Type == "text/html" {
			d.Body = stripHTML(d.Body)
		}
		d.Flags = Flags(m.Keywords["$seen"], m.Keywords["$flagged"], m.Keywords["$answered"], m.Keywords["$draft"],
			m.MailboxIDs["junk"], m.MailboxIDs["trash"], d.HasAttachment)
		names[d.ID] = m.ID
		if err := b.Upsert(context.Background(), []Document{d}); err != nil {
			t.Fatal(err)
		}
	}

	var resolve func(Node) Node
	resolve = func(n Node) Node {
		switch v := n.(type) {
		case And:
			out := And{}
			for _, c := range v.Nodes {
				out.Nodes = append(out.Nodes, resolve(c))
			}
			return out
		case Or:
			out := Or{}
			for _, c := range v.Nodes {
				out.Nodes = append(out.Nodes, resolve(c))
			}
			return out
		case Not:
			return Not{Node: resolve(v.Node)}
		case Term:
			if v.Field == FieldLabel {
				if id, ok := byName[strings.ToLower(v.Value)]; ok {
					return IDTerm(FieldLabel, id)
				}
				return None{}
			}
		}
		return n
	}
	for _, c := range file.Cases {
		q := Parse(c.Q, ParseOptions{NoFuzzy: true, Now: file.Now})
		root := And{Nodes: []Node{resolve(q.Root)}}
		for _, flag := range []string{FlagTrashed, FlagJunk} { // the search box's default (internal/api/search.go plan)
			if !q.Anywhere && !MentionsFlagPositively(q.Root, flag) {
				root.Nodes = append(root.Nodes, Not{Node: ExactTerm(FieldFlag, flag)})
			}
		}
		q.Root = root
		res, err := b.Search(context.Background(), q)
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, h := range res.Hits {
			got = append(got, names[h.ID])
		}
		slices.Sort(got)
		slices.Sort(c.Want)
		if !slices.Equal(got, c.Want) {
			t.Errorf("%q found %v, the cases say %v", c.Q, got, c.Want)
		}
	}
}

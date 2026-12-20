// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"mailroom/internal/mdn"
	"mailroom/internal/store"
)

// MDN/send refuses an automatic disposition BEFORE it touches anything: there is
// no store here, so reaching one would panic. That is the point of the control.
func TestMDNSendRefusesAnythingAutomatic(t *testing.T) {
	a := &API{}
	id := ulid.Make().String()
	for name, d := range map[string]mdnDispositionArg{
		"automatic action":  {ActionMode: "automatic-action", SendingMode: "MDN-sent-manually", Type: "displayed"},
		"automatic sending": {ActionMode: "manual-action", SendingMode: "MDN-sent-automatically", Type: "displayed"},
		"no modes":          {Type: "displayed"},
	} {
		_, serr := a.sendOneReceipt(context.Background(), ulid.Make(), "", mdnCreate{ForEmailID: id, Disposition: d})
		if serr == nil || serr.Type != setInvalidProps || !strings.Contains(serr.Description, "only when a person asks") {
			t.Errorf("%s: got %+v, want invalidProperties", name, serr)
		}
	}
	_, serr := a.sendOneReceipt(context.Background(), ulid.Make(), "", mdnCreate{ForEmailID: id,
		Disposition: mdnDispositionArg{ActionMode: "manual-action", SendingMode: "MDN-sent-manually", Type: "teleported"}})
	if serr == nil || serr.Type != setInvalidProps {
		t.Errorf("unknown type: %+v", serr)
	}
	_, serr = a.sendOneReceipt(context.Background(), ulid.Make(), "", mdnCreate{ForEmailID: id, IncludeOriginalMessage: true,
		Disposition: mdnDispositionArg{ActionMode: "manual-action", SendingMode: "MDN-sent-manually", Type: "displayed"}})
	if serr == nil || serr.Type != setInvalidProps {
		t.Errorf("includeOriginalMessage: %+v", serr)
	}
}

func TestReceiptProblemOrderAndKeywords(t *testing.T) {
	ok := mdn.Request{Address: "a@example.com"}
	for name, c := range map[string]struct {
		ev    store.EmailView
		req   mdn.Request
		junk  bool
		wantP string
	}{
		"clean":          {store.EmailView{}, ok, false, ""},
		"failed checks":  {store.EmailView{}, mdn.Request{Address: "a@example.com", Problem: mdn.ProblemReturnPath}, false, mdn.ProblemReturnPath},
		"junk keyword":   {store.EmailView{Keywords: []string{"$junk"}}, ok, false, "junk"},
		"junk mailbox":   {store.EmailView{}, ok, true, "junk"},
		"trashed":        {store.EmailView{Trashed: true}, ok, false, "trashed"},
		"own message":    {store.EmailView{LocallyAuthored: true}, ok, false, "ownMessage"},
		"answered":       {store.EmailView{Keywords: []string{"$MDNSent"}}, ok, false, "answered"},
		"answered lower": {store.EmailView{Keywords: []string{"$mdnsent"}}, ok, false, "answered"},
	} {
		if got := receiptProblem(c.ev, c.req, c.junk); got != c.wantP {
			t.Errorf("%s: problem = %q, want %q", name, got, c.wantP)
		}
	}
}

// An unverified receipt is a claim: it must never switch on `displayed`.
func TestUnverifiedReceiptNeverShowsAsDisplayed(t *testing.T) {
	now := time.Now()
	evs := []store.MDNEvent{
		{Recipient: "forged@example.invalid", Disposition: "displayed", Verified: false, ReportedAt: now},
		{Recipient: "real@example.net", Disposition: "displayed", Verified: true, ReportedAt: now},
		{Recipient: "deleted@example.net", Disposition: "deleted", Verified: true, ReportedAt: now},
	}
	d := displayedFor(evs)
	if d["forged@example.invalid"] != "" || d["real@example.net"] != "yes" || d["deleted@example.net"] != "" {
		t.Fatalf("displayedFor = %v", d)
	}
	for _, r := range receiptsObject(evs) {
		if (r["recipient"] == "forged@example.invalid") != (r["verified"] == false) {
			t.Errorf("verified flag wrong on %v", r)
		}
	}
}

func TestReceiptRequestObjectIsNullForOwnAndAbsent(t *testing.T) {
	if receiptRequestObject(store.EmailView{}, nil, false) != nil {
		t.Error("no body: want null")
	}
	b := &emailBody{hasReceiptRequest: true, receiptRequest: mdn.Request{Address: "a@example.com"}}
	if receiptRequestObject(store.EmailView{LocallyAuthored: true}, b, false) != nil {
		t.Error("a message the user sent must not offer a receipt")
	}
	o, _ := receiptRequestObject(store.EmailView{}, b, false).(map[string]any)
	if o["answerable"] != true || o["problem"] != nil {
		t.Errorf("got %v", o)
	}
}

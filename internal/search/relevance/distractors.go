// SPDX-License-Identifier: AGPL-3.0-only

package relevance

import (
	"fmt"
	"strings"
	"time"
)

// The mail nothing is about: what fills most of a real mailbox and what a
// ranker must not return. The shapes come from published formats, not from
// anybody's mail:
//
//   - newsletters: multipart/alternative (RFC 2046) with List-Id (RFC 2919),
//     List-Unsubscribe (RFC 2369) and one-click unsubscribe (RFC 8058)
//   - monthly statements and receipts: near-duplicates that differ by a month,
//     a number and an amount
//   - notifications from software, written by a template
//   - mailing list digests (RFC 1153) and single list posts
//
// Some of them use the words of the about queries in another sense (a software
// package, a memory leak, an order book), because a mailbox does.

type sender struct {
	name, slug string
	items      []string
}

func (s sender) host() string { return s.slug + ".example" }

type issuer struct{ name, slug, line string }

func (s issuer) addr() string { return "statements@" + s.slug + ".example" }

var statementIssuers = []issuer{
	{"Bluefin Card", "bluefin-card", "Purchases are listed in your account."},
	{"Copperline Bank", "copperline", "Transfers made on the last day appear next month."},
	{"Juniper Mobile", "juniper-mobile", "Calls, texts and data are listed by day."},
	{"Osprey Toll Roads", "osprey-tolls", "Crossings are listed by date and lane."},
	{"Halcyon Streaming", "halcyon-streaming", "Your plan is unchanged."},
}

func statementRef(i int, m time.Month) string { return fmt.Sprintf("statement/%d/%d", i, m) }

var newsletters = []sender{
	{"The Night Sky", "night-sky", []string{
		"Saturn sits low in the south after dusk, and its rings are nearly edge-on.",
		"A faint comet passes near the Pleiades this week; binoculars will show it.",
		"The next total lunar eclipse is visible from most of the Pacific.",
		"Readers sent us forty photographs of the aurora. Three are below.",
		"How to clean a mirror without scratching the coating.",
	}},
	{"Checkmate Weekly", "checkmate-weekly", []string{
		"The Najdorf is back in fashion, and this game shows why.",
		"White to move and mate in four. The answer is at the bottom.",
		"Round nine ended in eleven draws and one very long endgame.",
		"Why strong players give up the bishop pair on purpose.",
		"An opening trap that wins a knight in eight moves.",
	}},
	{"Serif & Sans", "serif-sans", []string{
		"A close look at the ampersand in six italic typefaces.",
		"Kerning pairs that nobody checks until the poster is printed.",
		"The story of a wood type drawer found in an attic.",
		"Variable fonts: what the weight axis does to small sizes.",
		"Four posters set in a single typeface.",
	}},
	{"Branch Lines", "branch-lines", []string{
		"The last steam locomotive on the valley line returns in autumn.",
		"Signal boxes: a visit to one of the nine still in use.",
		"A model of the viaduct, built over thirty years at 1:76.",
		"Timetable quirks: the train that runs once a week.",
		"Restoring a brake van with volunteers and a borrowed crane.",
	}},
	{"Philately Post", "philately-post", []string{
		"A misprinted two-penny blue sold for more than its catalog value.",
		"How to soak stamps from paper without losing the gum.",
		"Watermarks explained, with a lamp and a black tray.",
		"New issues this month: lighthouses, moths and bridges.",
		"What perforation gauges measure.",
	}},
	{"Market Glance", "market-glance", []string{
		"Copper rose for a third week as stocks in warehouses fell.",
		"What an order book shows that a price chart does not.",
		"Bond yields slipped after the central bank left its rate alone.",
		"Shipping indexes and what they say about trade.",
		"Three charts on the price of coffee.",
	}},
}

var shops = []issuer{
	{"Papercrane Stationery", "papercrane", "notebook, dotted"},
	{"Quartz Coffee", "quartz-coffee", "espresso beans, 1 kg"},
	{"Threadbare Socks", "threadbare", "wool socks, pair"},
	{"Otter Cycles", "otter-cycles", "inner tube, 700c"},
	{"Marmalade Records", "marmalade-records", "vinyl, second hand"},
}

var notices = []sender{
	{"Buildkeeper", "buildkeeper", []string{
		"The nightly build of parser-core passed in %d minutes.",
		"Package tarball-utils was published as version 1.%d.0.",
		"Tests failed on branch cleanup-%d: 3 of 1,204.",
		"Memory leak check on worker-%d found nothing.",
	}},
	{"Taskboard", "taskboard", []string{
		"Card %d was moved to Review.",
		"You were assigned card %d: rename the settings page.",
		"Card %d is due tomorrow.",
		"A comment was added to card %d.",
	}},
	{"Photo Circle", "photo-circle", []string{
		"%d people liked your photo of the lighthouse.",
		"Your album now has %d photos.",
		"%d new followers this week.",
		"A photo you were tagged in has %d comments.",
	}},
	{"Shared Calendar", "shared-calendar", []string{
		"Weekly sync moved to room %d.",
		"Planning session in room %d was canceled.",
		"Room %d is free again at three.",
		"New event: stand-up, room %d.",
	}},
}

var listPosts = []string{
	"The macro expands twice when the header is included from both places. Moving the guard fixes it here.",
	"I would keep the old flag for one more release and print a warning. People script against it.",
	"Has anybody measured the new allocator on small boards? Mine gets slower after about an hour.",
	"The manual page still describes the behavior before the rewrite. Patch attached.",
	"Sorting by inode instead of name made the walk twice as fast on spinning disks.",
	"I can reproduce it with an empty locale. With any locale set, the output is right.",
	"Please bottom-post, and trim what you quote. The archive is hard enough to read.",
	"The regular expression backtracks badly on long lines without a match. A test case follows.",
	"We could drop support for the old compiler now that the last distribution has moved on.",
	"Renaming the variable hid the bug. The buffer is still one byte short.",
}

func (b *builder) distractors() {
	pick := func(from []string) string { return from[b.rng.IntN(len(from))] }

	for i := range 120 {
		n := newsletters[i%len(newsletters)]
		order := b.rng.Perm(len(n.items))
		issue := 200 + i/len(newsletters)
		var text, html strings.Builder
		for _, k := range order[:3] {
			fmt.Fprintf(&text, "%s\n\n", n.items[k])
			fmt.Fprintf(&html, "<p>%s</p>\n", n.items[k])
		}
		text.WriteString("You receive this because you subscribed. Unsubscribe at any time.")
		html.WriteString(`<p style="font-size:11px">You receive this because you subscribed. Unsubscribe at any time.</p>`)
		b.add("", b.anyDate(), mail{
			from: address(n.name, "news@"+n.host()), to: owner,
			subject: fmt.Sprintf("%s, issue %d", n.name, issue),
			text:    text.String(),
			html:    "<html><body><h1>" + strings.ReplaceAll(n.name, "&", "&amp;") + "</h1>\n" + html.String() + "</body></html>",
			headers: []string{
				fmt.Sprintf("List-Id: %s <news.%s>", strings.ReplaceAll(n.name, "&", "and"), n.host()),
				fmt.Sprintf("List-Unsubscribe: <https://%s/u/%d>", n.host(), i),
				"List-Unsubscribe-Post: List-Unsubscribe=One-Click",
			},
		})
	}

	for i, s := range statementIssuers {
		for m := time.January; m <= time.December; m++ {
			at := time.Date(corpusStart.Year(), m+1, 3, 6, i, 0, 0, time.UTC)
			b.add(statementRef(i, m), at, mail{
				from: address(s.name, s.addr()), to: owner,
				subject: fmt.Sprintf("Your %s statement is ready", m),
				text: fmt.Sprintf("Hello Sam,\n\nYour statement for %s %d is ready.\n\nTotal: %d.%02d\nStatement number: %d\n\n%s",
					m, corpusStart.Year(), 10+b.rng.IntN(400), b.rng.IntN(100), 100000+b.rng.IntN(900000), s.line),
			})
		}
	}

	for i := range 60 {
		s := shops[i%len(shops)]
		qty, price := 1+b.rng.IntN(4), 300+b.rng.IntN(2000)
		no := 40000 + b.rng.IntN(50000)
		b.add("", b.anyDate(), mail{
			from: address(s.name, "shop@"+s.slug+".example"), to: owner,
			subject: fmt.Sprintf("Receipt %d", no),
			text: fmt.Sprintf("Thank you for your purchase.\n\n%d x %s   %d.%02d\nTotal   %d.%02d\n\nPaid by card.",
				qty, s.line, price/100, price%100, qty*price/100, qty*price%100),
		})
	}

	for i := range 110 {
		n := notices[i%len(notices)]
		body := fmt.Sprintf(pick(n.items), 2+b.rng.IntN(90))
		b.add("", b.anyDate(), mail{
			from: address(n.name, "notify@"+n.host()), to: owner,
			subject: body,
			text:    body + "\n\nYou can change which notifications you get in your settings.",
			headers: []string{"Auto-Submitted: auto-generated", "Precedence: bulk"},
		})
	}

	const listHeader = "List-Id: Small tools <small-tools.lists.example>"
	for range 30 {
		order := b.rng.Perm(len(listPosts))
		volume := 1 + b.rng.IntN(300)
		var text strings.Builder
		fmt.Fprintf(&text, "Small-tools Digest        Volume 12 : Issue %d\n\n%s\n\n", volume, strings.Repeat("-", 70))
		for n, k := range order[:4] {
			fmt.Fprintf(&text, "Message: %d\nFrom: member%d@lists.example\nSubject: Re: patch review\n\n%s\n\n%s\n\n",
				n+1, k, listPosts[k], strings.Repeat("-", 30))
		}
		fmt.Fprintf(&text, "End of Small-tools Digest\n%s", strings.Repeat("*", 25))
		b.add("", b.anyDate(), mail{
			from: "small-tools-request@lists.example", to: "small-tools@lists.example",
			subject: fmt.Sprintf("Small-tools Digest V12 #%d", volume),
			text:    text.String(), headers: []string{listHeader, "Precedence: list"},
		})
	}
	for range 40 {
		k := b.rng.IntN(len(listPosts))
		b.add("", b.anyDate(), mail{
			from: fmt.Sprintf("member%d@lists.example", k), to: "small-tools@lists.example",
			subject: "[small-tools] Re: patch review",
			text:    listPosts[k], headers: []string{listHeader, "Precedence: list"},
		})
	}
}

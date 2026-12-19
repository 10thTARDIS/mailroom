# ADR-063: Link warnings — the signals, and how a warning reaches the user

- **Status:** Proposed (2026-12-19). The operator accepts or amends the
  decisions listed at the end.
- **Issue:** #316 (part of #11). Implemented by #317 (report), #318 (analysis
  and API), #319 (the warning in the web client), #320 (the lookalike rule).
- **Builds on:** ADR-026 (the egress guard: nothing here fetches anything),
  ADR-037 (encrypted mail is analysed at read time, never indexed or stored),
  ADR-060 (stable API: additive changes, revisions), `docs/hostile-content.md`
  §2.1 (the render sandbox) and §3 ("the user clicking a phishing link"),
  `internal/senderwarn` (the sender-domain lookalike machinery this reuses).

## Context

A link in an HTML message renders inside the sandboxed, opaque-origin iframe
(`web/src/app/ui/messageDocument.ts`, sandbox
`allow-popups allow-popups-to-escape-sandbox allow-scripts`). The server
sanitiser (`internal/api/sanitize.go`) keeps only `http`, `https`, `mailto` and
`tel` hrefs (`safeLinkURL`; `javascript:`, `data:`, `vbscript:`, `file:`,
`blob:` and anything unparseable are already gone and are not restorable), and
forces `target="_blank" rel="noopener noreferrer nofollow"` on every anchor
(`forceLinkSafety`). A click opens the destination in a new tab directly.
Nothing in Mailroom sees the click, so nothing can warn before it.

`docs/hostile-content.md` §3 lists "the user clicking a phishing link" as not
defended, and the feature matrix places URL warnings in v2 (#11), sharing
`senderwarn.Skeleton` with the sender-domain warning. That warning taught two
things this ADR keeps (see the package comment in `internal/senderwarn`):

- **A marker that fires on most mail is worse than no marker.** "External
  sender" and "display name matches a contact" both measured as near-useless:
  they fire on ordinary, legitimate mail and train people to ignore them.
- **What survives is a visual collision with a domain the user actually knows.**

Ordinary commercial mail is hostile to naive link heuristics. Newsletters route
nearly every link through an email-service-provider click-tracking host, so
"the text says one domain and the link goes to another" is the normal case,
not the suspicious one. Plain `http:` links are common in older mailing lists.
Internationalised domains are legitimate. So precision decides this design:
**friction on ordinary links trains users to click through, which is worse
than no warning.**

Plain-text bodies render as text in a `<pre>` in our own DOM (`ThreadPane`).
Their URLs are not linkified today: they are not clickable at all.

## Decision

### 1. Two strengths: WARN and ANNOTATE

Every link gets zero or more **findings**. Each signal (§3) is either:

- **WARN**: clicking the link goes through a Mailroom warning page first
  (§2). Used only for signals whose false-alarm rate on real mail has been
  reviewed and found low (§4).
- **ANNOTATE**: no friction. The finding is part of the message's data (§5),
  listed in the message's link summary in the web client (#319), and visible
  to API clients and agents. A click goes straight through as today.

**Every signal ships as ANNOTATE.** A signal is promoted to WARN only by a
later change, after the per-signal review in §4.

### 2. The mechanism: the server rewrites WARN links, on request, to an index route

When a client asks for it (an `Email/get` argument, §5), the sanitiser rewrites
the `href` of each anchor carrying a WARN finding to a Mailroom route of the
form `/go/<emailId>/<partId>/<n>`, where `n` is the link's index in that body
part. The route is a page of the web client: it calls `Email/get` for that
message (the user's own session, RLS, the device policy all apply as for any
read), looks up link `n` of part `partId` in the message's `linkFindings`, and
shows the warning (§7). It **never redirects**: the destination is reached only
by the user pressing a labelled control on that page.

Why this, and not the alternatives the issue named:

- **It is not an open redirect, by construction.** The route takes no URL and
  carries no signature or secret. It can only show a destination that the
  stored message itself names, to the signed-in owner of that message. A
  crafted `/go/...` path from anyone else is a not-found, and from the owner it
  shows them a link from their own mail, with the warning.
- **It fails closed.** The anchor's `href` no longer contains the destination,
  so every way of following the link goes through the page: a click,
  Enter on a focused link, middle-click, "Open in new tab", or "Copy link
  address" and pasting it. If the page cannot load (offline, with the
  ADR-059 cache), the link cannot be followed from the message, which is the
  safe failure for a link already judged suspicious. The page offers to copy
  the real address.
- **It keeps the frame's one script exactly as narrow as it is.** The
  content-fit reporter still only posts its height.
- **It leaves other clients alone.** Rewriting happens only when the client
  asks for it. A third-party JMAP client, or a first-party app with its own
  warning UI, receives the message's real hrefs plus the structured findings.
  This matters for the stable API: `htmlBody` content does not change under
  anyone who did not opt in.

**Rejected: (a) a signed interstitial URL** (`/go?u=<url>&sig=HMAC(...)`).
It needs a secret, a key-rotation story and an expiry that breaks old links,
and it still takes a URL as input. The index route gets the same result with no
secret because the server can recover the URL from the message.

**Rejected: (b) the frame's reporter intercepts clicks and posts to the
parent.** It widens what the sandboxed script does (it must listen for clicks
and read anchors), and it fails open:
- "Open link in new tab" and "Copy link address" from the browser's context
  menu never reach the page's script, so the warning is skipped;
- the native hover status bar would still show the real destination, which
  helps, but a disabled or broken reporter (or a blocked hash) silently
  removes the warning, and nothing would notice.
The trade (b) wins, the native hover preview of the real URL, is recovered in
(§7) by showing the destination prominently on the page. For ANNOTATE-only links,
which are most links, hover behaves exactly as today because nothing is
rewritten.

**Rejected: rewriting in the browser before the HTML enters the frame.** The
parent would have to parse hostile HTML in our own origin. The server already
parses it into a tree it trusts (§2.1 Layer 2), so the rewrite belongs there,
in the same pass.

### 3. The signals

All of them read the link's parsed URL (WHATWG parse, the same pre-parse
normalisation as `normalizeURL`) and, where they compare domains, the
**registrable domain** (`publicsuffix.EffectiveTLDPlusOne`, as
`internal/ml/orgdomain.go` already uses). Only `http` and `https` links are
judged; `mailto` and `tel` carry no findings. Nothing is fetched or resolved to
evaluate any signal (§8).

| Signal | Fires when | Strength at launch | Candidate for WARN |
|---|---|---|---|
| `userinfo` | The URL has a userinfo part (`https://bank.example@evil.example/`, `https://user:pass@host/`). | ANNOTATE | **Yes, first.** Practically never legitimate in mail, and the reader sees the wrong host first. |
| `lookalikeKnown` | The host's registrable domain has the same `senderwarn.Skeleton` as a **known** domain and is not that domain. "Known" is the rule #320 settles for senders: a domain the user has written to or has a contact at, never merely one that sent them mail. | ANNOTATE | **Yes.** It is the one rule the sender work showed survives contact with real mail. |
| `textMismatch` | The anchor's visible text, trimmed, is itself a URL or bare host (it parses as one, with a dot and a known public suffix), and its registrable domain differs from the href's. Not when the text is ordinary words ("Read more"). | ANNOTATE | **Only the narrow form:** when the text's domain is a known domain *and* the href's is not. The broad form fires on every click-tracked newsletter. |
| `confusableHost` | The host has a label that mixes scripts (per Unicode script, ignoring Common/Inherited), or contains characters the confusables table maps across scripts, after decoding `xn--` labels. | ANNOTATE | Maybe, after the report. Mixed scripts in one label are rare and suspicious; single-script IDNs are not flagged at all. |
| `punycode` | The host has an `xn--` label (decoded for display). | ANNOTATE | **No.** Internationalised domains are legitimate; the wording must not accuse (as `senderwarn.PunycodeDomain` already says). |
| `ipLiteral` | The host is an IPv4 or IPv6 literal (including the decimal/hex/octal integer forms a browser accepts). | ANNOTATE | Maybe, after the report. Rare and often hostile, but some legitimate notifications use them. |
| `insecure` | The scheme is `http`. | ANNOTATE | **No.** Common in older mail; the browser already marks the page. |

A link may carry several findings. The web client shows the strongest finding's
wording first. Wording is plain and does not accuse: it says what is true about
the link ("The address hides where it really goes: it opens evil.example"), never
"this is phishing".

### 4. Promotion from ANNOTATE to WARN is measured, per signal

Before any signal warns, #317's read-only `mailroom-admin link-report` runs on
real mailboxes and reports, **per signal**, the messages hit, the distinct
hosts and a sample of hits for review by eye, with the number of messages
examined (CLAUDE.md: never one total, and a bound is stated). A signal is
promoted only after that review shows its hits are overwhelmingly worth
friction. Promotion is a code change in a release, with the review's general
finding (no instance numbers) in its PR. The report also measures how many
links per message each signal touches, so a promoted signal that would warn on
most of a newsletter is caught before it ships.

### 5. API: findings as data, rewriting on request

- **`Email/linkFindings`** (read-only, computed at `Email/get` time, never
  stored): for each `text/html` and `text/plain` body part, the list of `http`/
  `https` links in document order, each with `partId`, `index`, `href` (the real
  destination), the host as displayed (`xn--` decoded), and `findings` (signal
  names, plus `strength`: `warn` or `annotate`). Plain-text parts get findings
  too, from the URLs in the text, even though the web client does not make them
  clickable (§6).
- **`Email/get` argument `guardLinks: true`**: rewrite WARN anchors in the
  returned HTML body values to the §2 route. Off by default. The web client sets
  it.
- A new capability **`urn:mailroom:linkwarnings`**, revision 1, **experimental**
  until at least one signal has been promoted and the shape has held for a
  release; then stable. The device policy allows it (it is a read). Its page goes
  in `docs/api/`.
- Encrypted mail: findings are computed on the decrypted body at read time, like
  the body itself (ADR-037), and never persisted.

### 6. Plain-text bodies stay unlinked

Plain-text URLs remain non-clickable text in the web client, as today. There is
nothing to intercept, and copying an address out of a message is the user's
deliberate act. Making them clickable is a separate change. If it is ever made,
those links must go through exactly this classifier and route, with no second
code path. Their findings still appear in the link summary.

### 7. The warning page (#319)

- A full page in the web client, opened in the new tab the click opens, with
  `Referrer-Policy: no-referrer`; it prefetches nothing.
- A heading that names what is wrong in plain words, then the destination: the
  registrable domain large and emphasised (not by colour alone), the full URL in
  a selectable monospace field, a "Copy the address" control.
- Two controls: **"Back to the message"** (the default focus; it navigates to the
  message in Mailroom) and **"Open <domain> anyway"**, an anchor with
  `rel="noopener noreferrer"` to the real URL. There is no automatic redirect and no
  countdown.
- Keyboard-reachable, visible labels matching accessible names, correct at 200%
  zoom and on a phone, covered by the a11y lane.
- The page records nothing: no Activity entry, no metric naming a destination.
  Standard request logs see only the ids in the path, never a URL.

### 8. Privacy

No link is fetched, resolved, expanded or looked up anywhere to evaluate it:
no DNS, no HTTP, no reputation service, no URL-shortener expansion. Every signal
is computed from the message's own bytes and the user's own known-domain set.
Clicks are not tracked. The only network request a warning causes is the user's
own browser loading Mailroom's page.

### 9. Agents (MCP)

An agent reading a message sees the real `href`s in the text under
`untrusted_content` as today, never a `/go/` URL, plus each link's findings as
structured data next to it. An agent is the reader most likely to follow a link
mechanically, so it gets the same information as the user, and the tool
description says findings are Mailroom's analysis while the links themselves are
third-party content.

### 10. Negative controls that must exist

- Each signal has a seeded hostile case that fires it, and an ordinary
  newsletter fixture (click-tracked links, `http` links, a legitimate IDN) that
  fires no WARN-candidate signal except where the table above says it should.
- Removing a detector makes its seeded case pass undetected (the report test,
  #317).
- With `guardLinks`, a WARN anchor's href contains no part of the destination;
  without it, the HTML is byte-identical to today's.
- The `/go/` route for another user's message is a not-found; an out-of-range
  index is a not-found; the route never issues a redirect status.

## Consequences

- Most links in most mail are untouched: they carry ANNOTATE findings at most,
  and hover and click work as today.
- A WARN link's hover preview shows a Mailroom address rather than the
  destination. The page shows the destination prominently instead. This is the
  price of failing closed.
- A WARN link cannot be followed from the message while offline.
- Third-party clients and apps get the findings and decide their own UI; nothing
  changes for them unless they ask.
- The sender lookalike work and this share `Skeleton` and the known-domain
  index, so #320's change to the definition of "known" applies to both.

## Questions for the operator

1. **Mechanism:** accept the on-request server rewrite to an index route
   (`/go/<emailId>/<partId>/<n>`), rejecting the signed URL and the frame click
   intercept? *Recommendation: yes.*
2. **Which signals may become WARN after the report:** `userinfo` and
   `lookalikeKnown` first; `textMismatch` (narrow form), `confusableHost` and
   `ipLiteral` only if the report supports them; `punycode` and `insecure` never.
   *Recommendation: yes, as listed.*
3. **Plain-text URLs stay non-clickable** (findings still listed)?
   *Recommendation: yes; linkifying is a separate decision.*
4. **Agents see findings** as structured data beside the real hrefs?
   *Recommendation: yes.*

## References

- `docs/hostile-content.md` §2.1, §2.12 (added with this ADR), §3
- `internal/api/sanitize.go` (`safeLinkURL`, `forceLinkSafety`, `normalizeURL`)
- `internal/senderwarn` (`Skeleton`, `Index`)
- `internal/ml/orgdomain.go` (registrable domain)
- #11, #36, #316–#320

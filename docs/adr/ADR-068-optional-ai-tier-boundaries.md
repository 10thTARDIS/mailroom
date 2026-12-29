# ADR-068: The optional AI tier: providers, what is sent, consent, output and budgets

- **Status:** Accepted (2026-12-25). Q158 answered by the maintainer as recommended.
- **Issue:** #352 (parent #4). Carried out by #353–#359.
- **Amends:** spec §8 (T2: providers are set up by the operator; cold-start labeling is not part of it), §9 (threat table) and §11 (threat model); feature matrix §2, §3, §5, §6.
- **Builds on:** ADR-026 (one guarded way out of the server), ADR-037 (decrypted PGP text never persists), ADR-042 and ADR-044 (AI assistants, `untrusted_content`), ADR-053 (Activity).

## Context

The tier adds summaries, translation, date extraction, reply drafts and natural-language search, using a language model the operator chooses. Mailroom is complete without it.

It is the first feature that takes mail text and hands it to another program, and the first that shows text nobody wrote. The harms, worst first:

1. **Mail reaches a company the user did not agree to.** It cannot be taken back.
2. **A message gives the model instructions.** Anyone can send mail, so anyone can write part of the prompt.
3. **Mailroom states something false in its own voice**: a wrong date, a dropped "not".
4. **An unexpected bill, or a server too busy to deliver mail.**

No defense reliably stops a model from following instructions found in its input. So this design does not depend on one: it limits what the output can do (section 4) and who can be affected (section 2).

## Decision

### 1. Providers are set up by the operator (Q158)

- A provider is an OpenAI-compatible endpoint in the server's configuration: name, address, model, a secret file for its key, and limits. Users choose among them and cannot add an address.
- **Local or outside.** A provider is *outside* unless the operator declares it local **and** every address its host resolves to is private. A provider declared local that resolves to a public address is refused when the connection is made, not only at startup.
- Mailroom cannot see past the endpoint. A program on the operator's network that forwards to a company looks local. The setting's documentation says the operator must declare it as outside.
- Connections go through `internal/egress` with a policy of their own: only the configured host and port, no redirects. Private addresses are allowed for a declared-local provider and for nothing else. Shared address space (100.64/10) counts as private here, because overlay networks use it; link-local does not, because cloud metadata services are there. An outside provider needs `https`.
- **Why not user-added addresses:** a user could make the server connect to machines on the operator's network, or send their mail anywhere with the operator's server as the sender. If it is wanted later, it can be limited to public `https` addresses.

### 2. What is sent

| Content | Sent? |
|---|---|
| The visible text of the message or thread the user asked about | Yes, up to a size cap per call. When something is cut, the result says so |
| Sender name, date, subject | Yes. The user's own messages in a conversation say "the reader" in place of their name (#609) |
| Other headers, recipients' addresses, Bcc | No |
| Web addresses in the text | **Only the host.** Full links often work as passwords: sign-in, reset and unsubscribe links |
| Text hidden in the HTML | No. It is where planted instructions usually sit, and the user cannot see it |
| Attachments, and text extracted from them | No, in the first version |
| Mail that arrived encrypted, open or not | **Never** (ADR-037). A thread result says how many messages were left out |
| Mail in Junk | No |
| The user's contacts, labels, settings, other mail | No |

- One call covers one message, or one thread. Mail from different threads is never put in one prompt, so a message can only affect a result about its own conversation.
- A **reply draft** sees only the message being answered and what that message quotes. A thread can contain messages this recipient never received, and a draft must not repeat them.
- **Tasks and dates** are looked for in one message (#354). Asked about a whole thread, a model also offered the dates that a later message had changed, in 12 of 28 cases.
- One-time codes in the text are sent like other words. There is no reliable way to recognize them, and the consent text says that whole messages are sent.

### 3. Consent, and when it runs

- **Off for each user until they turn it on**, for local providers too.
- An **outside** provider also needs the user's consent on a page that names the company's host and lists what is sent. Consent is stored with the time and covers one host and one model. If the operator changes either, it no longer counts and the user is asked again.
- Consent is read immediately before the connection is made. Withdrawing it stops new calls at once and cancels one in progress. It cannot recall what was already sent, and the page says so.
- **Only when the user asks, one action at a time.** Nothing runs on arrival, in the background, or in advance. That keeps cost, load and disclosure tied to something the user did.
- An operator cannot give consent for a user.
- **One record is both the choice and the consent** (#353). Turning AI help on records the provider, host, model and whether it was outside, and for an outside provider all of them must still match. A person who turned on a local provider has therefore not agreed to a company, even one the operator later puts under the same name.

### 4. Output is untrusted text

- Shown as plain text: no HTML, no Markdown, no images, no clickable links. A link or image is how planted instructions would send data out.
- The request offers the model no tools. Nothing Mailroom does is triggered by output: not a send, move, label, rule, snooze or search.
- What a feature uses beyond plain text is checked by ordinary code first. A date or task must quote words that are in the message. A search must parse as Mailroom's own query, and is shown as parts the user can edit.
- A reply draft is put in the editor only when the user picks it, and sending it is the user's own action.
- Everything generated is labeled as generated, with the provider's name, and keeps the original one step away.

What is left: a message can still make its own summary or translation wrong, or make it say "call this number". The label and the original beside it are the defense. #354 tests for it with hostile mail and each feature has to pass.

### 5. Nothing generated is stored

- Results live in the open page and are gone when it closes. There is no database column, cache file, index entry or log line with them, so there is nothing to export or to purge when a message is deleted.
- Text the user puts in a draft is then the user's draft, and is stored like any other.
- **The cost:** opening a long thread again and asking again runs the model again. If that turns out to be slow enough to matter, storing results can be decided then, with purge and export rules.
- This settles for #355 and #357 what "cached as the ADR allows" means: in the client's memory, dropped when the thread changes.

### 6. Budgets

- Each user has a token budget over the last 24 hours, as AI assistants' keys do (ADR-042). The operator sets one limit for everyone. **Zero means off.** `users.quota_llm_daily_tokens` stays unused: a limit per person can be added when somebody needs one.
- Before a call, the estimated input plus the maximum output is **reserved** in one statement. If it does not fit, no connection is made and the user is told when more becomes available. Afterwards the reservation is replaced with the usage the provider reports.
- If the provider reports nothing, or the server stops mid-call, the reservation stands. An estimate can be too low, so one call can overshoot. The next is then refused.
- Also: one call at a time per user, a limit for the whole server, and a time limit per call.
- The queue for these calls is separate from mail sync, so a slow model cannot delay mail.

### 7. The record

Each call adds a row to Activity: feature, provider, local or outside, number of messages, tokens and outcome. Never content. A provider's error text is not logged, because it can repeat the prompt.

### 8. AI assistants stay separate

- A user's own AI assistant reads mail with its key's permissions (ADR-042). This tier is for users without one.
- **A key cannot use this tier.** An assistant has a model already, and this way a key never spends the user's budget or relies on consent the user gave for something else.
- The two share the rules on content where they meet: encrypted mail, and mail text treated as data.

### 9. Schema

- `app.ai_providers` was made for user-added endpoints. No code reads or writes it.
- Expand: add `app.ai_consents` (user, provider, host, model, given, withdrawn) and `app.ai_usage` (user, provider, feature, reserved, used, time), both with forced row-level security. Neither is exported: they describe this server, as `ai_providers` does today.
- `ai_consents` has at most one row in force for each user. A row in `ai_usage` is written before the call and is what Activity lists.
- Contract, in a later release: drop `ai_providers` and `users.quota_llm_daily_tokens`, after a report that it is empty everywhere it is checked.
- The capability `urn:mailroom:assist` is advertised only when the user has a usable provider, so with none configured there is nothing in the API or the interface.

## Threat model additions (spec §9 and §11)

| Threat | What limits it |
|---|---|
| A message instructs the model | No tools, no actions, plain text, one conversation per call, spans and queries checked by code |
| Mail sent to an outside provider without agreement | Operator-only addresses, per-user consent checked before connecting, local providers held to private addresses |
| Mail kept by an outside provider | Not preventable by Mailroom. Stated on the consent page |
| Links that work as passwords reach a provider | Reduced to the host before sending |
| The server used to reach internal machines | Users cannot set an address. One host and port per provider, no redirects |
| Full server compromise | Also yields provider keys, and the attacker can send mail text to any provider. The mail itself is already lost in that case |

## Rejected

| Alternative | Why |
|---|---|
| Ask the model to ignore instructions, and rely on that | Worth doing, not worth relying on. It fails sometimes, and nobody notices |
| Summaries prepared when mail arrives | Sends every message, spends the budget on mail nobody opens, and gives every sender a way to run the model |
| The operator consents for everyone | The mail belongs to the user |
| Give the model Mailroom's tools | Turns a planted sentence into an action. AI assistants already cover this, with scopes and approvals |
| Store results per thread | See section 5 |
| Remove names and addresses before sending | Unreliable, and it would suggest a privacy that is not there |

## Consequences

- With nothing configured, Mailroom behaves exactly as it does now.
- Someone who only has an outside provider can use the tier once the operator adds it and they agree.
- Users cannot bring their own key in the first version.
- Nothing here has been measured. Whether a model that runs without a GPU is good and fast enough is for #354 and each feature's own report.

## Decisions recorded

Answered on 2026-12-25, each as recommended.

| Question | Answer |
|---|---|
| Q158: who may connect a model, and may it be an outside company's? (section 1) | The operator connects models, outside companies included, with each person's consent. |

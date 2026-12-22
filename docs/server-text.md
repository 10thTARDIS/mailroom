# Text the server writes

Most of what Mailroom says is written by the web app and translated through its locale files (`docs/translating.md`). A little is written by the server: the sign-in, error and app-approval pages, the emails Mailroom sends, and a few push notifications. This page says how that text reaches a language, which of it is translated, and which stays English on purpose.

## How it works

- **One catalog.** The words live in `web/src/app/locales/*.ts`, the only place a translator works. Server sentences are the keys that start with `signin.` or `server.`, plus the scope words (`apiKeys.scope.*`) and the two ask-first sentences (`apiKeys.create.askFirstFor`, `apiKeys.create.askFirstHint`) that the approval page shares with the key dialog.
- **A generated copy.** `cd web && npm run gen:server-catalog` writes `internal/servertext/catalog.gen.json`: only the server's keys, for English, the pseudo-locale and every translation file. The Go server embeds it. There is no second hand-kept copy.
- **A check that it is current.** `web/src/app/serverCatalog.test.ts` runs in CI and fails when the checked-in file is not what the generator produces now. Change an English sentence, run the command, commit the file. A Go test (`internal/servertext`, `TestEveryKeyIsUsedAndDefined`) fails when Go code names a key the catalog lacks, or the catalog holds a server key no Go code uses.
- **Which language.** The server picks it for each request or email: the user's saved language (`DeskPreferences.language`, set in Settings, Look and feel, once more than one language exists), then the browser's `Accept-Language`, then English. This is the same order the web app uses. A key a language lacks falls back to English one key at a time, so a half-translated language is usable. Before sign-in there is no saved language, so the sign-in page follows `Accept-Language` only. An email has no browser, so it uses the saved language, then English.
- **The pseudo-locale.** `?pseudo` on the sign-in page, or the saved language `pseudo`, shows every server sentence accented and lengthened. `Accept-Language` never selects it.
- **Word order stays the translator's.** Every sentence is a whole key with `{params}` for the values that vary (an app's name, a host). Where markup surrounds a value (a bold app name), the catalog string stays plain text and the page wraps the value, so a translation never carries HTML.

## What is translated

| Where | Kind | Translated | Notes |
|---|---|---|---|
| Sign-in page: title, tagline, heading, button, the five refusal and notice sentences, the dev-auth warning, the theme control | page | yes | `signin.*` |
| App-approval page (scopes, groups, accounts, limits, the typed confirmation, buttons, the validation messages) | page | yes | `server.consent.*`, `apiKeys.scope.*` |
| Typed confirmation for sending and deleting together | page | yes | The phrase shown in the user's language is accepted, and so is the English phrase. |
| Sign-in-an-app page for Mailroom's own apps | page | yes | `server.app.*` |
| Error pages (request cannot continue; too long to continue) and every message on them | page | yes | `server.error.*`, `server.page.*` |
| Device-alert email: subject and body | email | yes | `server.deviceAlert.*` |
| Device-alert push notification: title and body line | push | yes | Same words as the email. |

## What stays English

| Where | Why |
|---|---|
| `mailroom-admin` and the other operator tools' output | The decision: it is for operators, and its exact words are what they search for. |
| Logs, metrics, health probes | Operator output. |
| API `description` and error strings (JMAP method errors, `invalidProperties` messages) | Developer-facing and part of the stable API. Clients show their own words. |
| The technical reason inside "This application could not be verified: {why}" | A short English reason from the address check, inside a translated sentence. |
| Refusals from the key validator shown on the approval page (for example a limit over the server's maximum) | The same text the API returns for the same refusal. |
| Plain-text status replies (`unauthorized`, `not found`, `service unavailable`) | Machine responses. |
| OAuth `error_description` values sent back to an app's redirect address | Protocol text for the app, not for the person. |
| The public key page other people open to fetch someone's key | Seen by recipients, not by the user, and no saved language applies. |
| Read-receipt (MDN) text | Written to another person, whose language Mailroom does not know. |
| Out-of-office replies and anything the user writes | The user's own words. |
| Push notification titles and bodies for new mail, agent alerts and account reconnect notices | Not in the 2.2 decision (pages, emails and Activity). They are the next to move: each is a sentence the catalog can hold, written where the notification is built. |
| An unnamed device ("Unnamed device") stored when an app gives no device name | Stored text, written once at sign-in. Follow-up: store nothing and let the app say it. |
| Parts of the **device description** in Activity and Signed-in devices: "Browser on System", "Unknown browser", and "an app" | See Activity below. |

## Activity

Activity entries are **already stored and sent as facts**, not sentences: each entry is a `kind`, an `outcome` (the audit action), a `keyName`, a `method`, a `reason` code and a `count`, and the web app turns them into sentences in the reader's language (`activity.*` keys, `web/src/app/ui/settings/activity/model.ts`). Nothing about how they are stored needs to change, and the translated app already renders them in any language.

Two values the **server** composes into a fact are English words, and they show up inside the translated sentence:

- `device` on a sign-in entry is "Browser on System" (for example "Chrome on Windows") or "Unknown browser", built by `describeUserAgent`; on an app entry it is "App on Device" or "an app". The same string is `SignedInDevice.description`.
- `keyName` is the English "a sender" for a learned-sorting entry whose record is gone.

Fixing them means changing a stable API (`urn:mailroom:activity`, `urn:mailroom:devices`), additively: send the browser, the system and the device name as separate fields and let the app join them with a catalog sentence, and send nothing instead of "a sender". That is a capability revision with its own documentation, so it is a separate piece of work and these values stay English until then.

## Adding a server sentence

1. Add the key under `server.` in `web/src/app/locales/en.ts`, with a comment saying where it appears and what each `{param}` is.
2. Use it from Go with `loc.T("server.…", "param", value)` for text, or `loc.HTML(…)` for a sentence with a bold or code value around it.
3. Run `cd web && npm run gen:server-catalog` and commit the generated file.
4. Add the page or email to its pseudo-locale test if it is new: the test renders it with `?pseudo` or the pseudo locale and fails on any plain English word (`internal/servertext/pseudotest`).

# Translating Mailroom

How to add a language to the web app, and what a reviewer checks. English is the source of truth: every other language is a file of translations checked against it.

Server-made text (the sign-in, error and app-approval pages, and the emails Mailroom sends) is translated from the same files: translate its keys like any other. Which keys, how the server picks a language, and what stays English on purpose are in `docs/server-text.md`. Activity entries are sentences the app writes from facts the server stores, so they are ordinary keys here.

## Where the words are

| File | What it holds |
|---|---|
| `web/src/app/locales/en.ts` | Every word the app says, in English. The comment beside a key explains it. |
| `web/src/app/locales/<tag>.ts` | One file per language, named by its BCP 47 tag (`de.ts`, `pt-BR.ts`). It holds only the keys it translates. |
| `web/src/app/i18n.ts` | `t()` and `tCount()`, which pick the language and fall back to English. Don't edit it to add a language. |
| `web/src/app/localeCheck.ts` | The checks CI runs on every language file. |

## Add a language

1. Create `web/src/app/locales/<tag>.ts`:

   ```ts
   // SPDX-License-Identifier: AGPL-3.0-only
   // German. Reviewed by: (name or handle), (date).
   export default {
     "app.loading": "Deine E-Mails werden geladen…",
     "app.signedInAs": "Angemeldet als {email}",
   };
   ```

   The file only has to exist: the app finds it by name and loads it the first time someone picks the language.
2. Translate keys in any order. **A key you leave out shows in English**, one key at a time, so a half-done file is usable and nothing breaks.
3. Run the checks (next section).
4. Run `cd web && npm run gen:server-catalog` and commit the changed `internal/servertext/catalog.gen.json`. It is the server's copy of the keys it uses, and CI fails when it is stale.
5. Try it: open the app with `?locale=<tag>` on the address, for example `https://mail.example.com/?locale=de`. The sign-in page takes the same flag. Once a second language exists, Settings, Look and feel shows a Language picker; the choice is saved with the account, so the server's pages and emails use it too.

## The checks

`cd web && npx vitest run src/app/locales.test.ts` runs them, and CI runs them on every pull request. A language file fails when:

- **It has a key English doesn't.** That's usually a typo, or a key English removed. Delete it or fix the spelling.
- **Its `{params}` differ from English's.** `{email}`, `{n}` and the rest are filled in by the app. A missing one drops information, and an extra one shows on screen as `{name}`. Keep every parameter and its exact spelling. Move it anywhere in the sentence your language needs.

A missing key is never a failure: it falls back to English.

## Plurals

English has two forms, written as a pair of keys:

```ts
"undo.archived.one": "Archived 1 message",
"undo.archived.other": "Archived {n} messages",
```

The app picks the form with `Intl.PluralRules` for the language in use, so translate both. A language with more forms adds them **in its own file only**, with the same base key: `.zero`, `.two`, `.few` or `.many`. For example, Russian:

```ts
"undo.archived.one": "Архивировано {n} сообщение",
"undo.archived.few": "Архивировано {n} сообщения",
"undo.archived.many": "Архивировано {n} сообщений",
"undo.archived.other": "Архивировано {n} сообщения",
```

A plural form may leave out the number's parameter (`{n}` here; some languages say "a message" for one) but may not add a parameter English's `.other` doesn't have.

## Dates, numbers and sizes

Don't translate them in the catalog: the app formats them with `Intl` for the language in use. If a string builds a date or a number into text by hand, report it as a bug rather than translating around it.

## Words with one meaning

`docs/wording.md` is the English rulebook. Its glossary fixes one term per thing (Inbox, Starred, Junk, Important / Not important, Bundle and so on). **Pick one word in your language for each glossary term and use it everywhere.** Note your choices in a comment at the top of your file, so the next translator keeps them.

Safety text needs the most care: link warnings, junk, read receipts and encryption. A word that reassures where English warns (or the reverse) is worse than leaving the key in English.

## What a reviewer checks

A reviewer reads the language fluently and uses the app in it.

1. **Meaning:** each string says what the English says, no more and no less. Use the comment beside the English key for context.
2. **One term per thing:** the file's glossary choices are used consistently.
3. **Tone:** plain and direct, addressing the reader as English does ("you"). Use the familiar or the polite form, whichever the language's software usually uses, but pick one and keep it.
4. **Fit:** open the app at phone width (360 px) and on a desktop, and look for text that is cut off or overflows. The pseudo-locale (below) shows where text is tight before you start.
5. **Accessibility:** a button's visible label is also its spoken name, so translate them as a pair, never one without the other.

Record the review in the file's first comment (who and when).

## The pseudo-locale

`?pseudo` on the address shows the app in a made-up language: accented, about a third longer, with every `{param}` kept. Use it to find:

- **Text that isn't translatable:** anything still in plain English was written directly in the code instead of the catalog. Report it.
- **Layouts that break** when text gets longer.

A test renders screens in the pseudo-locale and fails if visible text skips the catalog. The same is done for the server's pages and emails (`?pseudo` on the sign-in page).

## Adding context for translators

If an English key is ambiguous out of context (a single word like "Open", or a label whose meaning depends on the screen), add a comment above it in `en.ts` saying where it appears and what it does. Comments cost nothing and are kept with the key.

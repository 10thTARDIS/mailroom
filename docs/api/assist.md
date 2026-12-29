---
urn: urn:mailroom:assist
stability: experimental
revision: 1
---
# AI help (`urn:mailroom:assist`)

Whether a person uses AI help and with which language model, and the questions it can
ask. The server's operator sets up the models; a person can only choose among them.

**The capability is there only on a server with a language model.** Without one the
session does not have it, a request that declares it is refused
(`unknownCapability`), and its methods do not exist. A client then shows nothing about
AI help. The session of an API key never has it.

A client must show what the person agrees to before it calls `Assist/turnOn`: the
`host`, the `model`, and for a model with `isExternal` that the text of messages goes to
that company and cannot be taken back.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.4.0 | The capability. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `providers` | Provider[] | The language models to choose from. |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"experimental"`. |

```json
"urn:mailroom:assist": {
  "providers": [
    { "name": "Model on this server", "host": "ollama:11434", "model": "example-model", "isExternal": false },
    { "name": "Example AI", "host": "api.example.com", "model": "example-large", "isExternal": true }
  ],
  "revision": 1, "stability": "experimental"
}
```

### Provider

| Property | Type | Description |
|---|---|---|
| `name` | String | What people see and choose. |
| `host` | String | Where questions go, with the port when it is not the usual one. |
| `model` | String | The model's own name. |
| `isExternal` | Boolean | True unless the operator declared that it runs on their own network. The server then refuses to connect to it at a public address. |

## Methods

**Who may call them**: a browser session. A first-party app device may call
everything except `Assist/turnOn` (`forbidden`). An API
key is refused all of them: it brings its own model.

`Assist/get`, `Assist/turnOn` and `Assist/turnOff` answer with the same object:

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `provider` | Object\|null | What the person agreed to: `name`, `host`, `model`, `isExternal` as they were then, and `agreedAt` (UTCDate). `null` when AI help is off. |
| `askAgain` | Boolean | True when `provider` does not count now, because an outside provider's host or model changed since, or it was on the operator's network then. Nothing is sent until the person agrees again. |
| `tokenLimit` | UnsignedInt | The tokens this person may use in any 24 hours. |
| `tokensUsed` | UnsignedInt | The tokens used or reserved in the last 24 hours. |

**Errors** of these three: `accountNotFound` when `accountId` is not the caller's own,
`invalidArguments`, `serverFail` when the store failed, and `unknownMethod` on a server
without a language model.

### Assist/get

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id. |

```json
["Assist/get", {}, "c0"]
```

```json
["Assist/get", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "provider": { "name": "Example AI", "host": "api.example.com", "model": "example-large",
    "isExternal": true, "agreedAt": "2026-03-01T10:15:00Z" },
  "askAgain": false, "tokenLimit": 100000, "tokensUsed": 5120
}, "c0"]
```

### Assist/turnOn

Records that the person agrees to use a language model, and replaces any they agreed to
before. A question that is still being answered by the earlier one is stopped.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id. |
| `name` | String | The provider's `name`. |
| `host` | String | The `host` the person was shown. |
| `model` | String | The `model` the person was shown. |

When no provider has all three, the call fails with `invalidArguments` and records
nothing. Read the session again and ask again.

```json
["Assist/turnOn", { "name": "Example AI", "host": "api.example.com", "model": "example-large" }, "c0"]
```

```json
["Assist/turnOn", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "provider": { "name": "Example AI", "host": "api.example.com", "model": "example-large",
    "isExternal": true, "agreedAt": "2026-03-01T10:15:00Z" },
  "askAgain": false, "tokenLimit": 100000, "tokensUsed": 0
}, "c0"]
```

### Assist/turnOff

Turns AI help off. No question is sent after it returns, and one that is being answered
is stopped. What was sent before cannot be called back.

**Arguments**

| Name | Type | Description |
|---|---|---|
| `accountId` | String | Optional. Omitted or the caller's own account id. |

```json
["Assist/turnOff", {}, "c0"]
```

```json
["Assist/turnOff", {
  "accountId": "01J0EXAMPLEACCOUNT0000000",
  "provider": null, "askAgain": false, "tokenLimit": 100000, "tokensUsed": 5120
}, "c0"]
```

## Asking

Six methods ask the model a question. They change nothing, and their answers are kept
nowhere: a client drops one when the page closes or the conversation changes.

**An answer is untrusted text.** Anyone who can send mail can influence it. Show it as plain
text, never as HTML or with links that can be followed, say which model wrote it, and
keep the original in reach. Never act on it without the person's own action.

**What is sent**: the sender's name, the date, the subject and the text people can see,
with only the host of each link. Never mail that arrived encrypted, mail in Junk, drafts,
deleted mail, addresses or attachments.

**Ask only when the person does.** Each question counts toward their daily limit, and can
take as long as the operator allows (two minutes unless set). Dropping the request stops it.
Each person has one question at a time.

Every answer has:

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `provider` | String | The name of the model that answered. |
| `isExternal` | Boolean | Whether it is an outside company's. |
| `isCut` | Boolean | Something is missing: the mail was longer than the model can read, or the answer longer than it may be. |

**Errors** of all six, beside `invalidArguments`, `accountNotFound`, `serverFail` and
`unknownMethod`:

| Type | Meaning |
|---|---|
| `assistOff` | The person has not turned AI help on. |
| `assistAskAgain` | The model changed since they agreed to it. |
| `assistBusy` | Another question of theirs is still being answered. |
| `assistNothingToRead` | There is no such message, or none that may be sent. `description` says whether that is because of encryption or Junk. |
| `overQuota` | They are over the daily limit. |
| `requestTooLarge` | The text is too long for this model (`Assist/improve` only). |
| `assistFailed` | The model could not be reached or gave no usable answer. |

`language` is a language tag. Its first part has to be one of `ar`, `bg`, `cs`, `da`, `de`,
`el`, `en`, `es`, `et`, `fi`, `fr`, `he`, `hi`, `hr`, `hu`, `id`, `it`, `ja`, `ko`, `lt`, `lv`, `nb`,
`nl`, `pl`, `pt`, `ro`, `ru`, `sk`, `sl`, `sv`, `th`, `tr`, `uk`, `vi` or `zh`. `timeZone` is an IANA name,
`UTC` when omitted. It decides what "tomorrow" means.

### Assist/summarize

Summarizes a conversation.

**Arguments**: `threadId` (Id), `language` (String), `timeZone` (String, optional),
`accountId` (optional).

| Name | Type | Description |
|---|---|---|
| `points` | Object[] | `text`, and `emailId` of the message it comes from, or `null` when the model named none. |
| `dropped` | UnsignedInt | How many lines were left out because they had a date, time or number that is not in the mail. |
| `messagesRead` | UnsignedInt | How many messages the model was given. |
| `leftOut` | Object | How many it was not given: `encrypted`, `junk`, `unreadable`, and `tooLong` for older ones that did not fit. |

```json
["Assist/summarize", { "threadId": "01J0EXAMPLETHREAD00000000", "language": "en", "timeZone": "Europe/Berlin" }, "c0"]
```

```json
["Assist/summarize", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "Model on this server", "isExternal": false, "isCut": false,
  "points": [{ "text": "The repair is on 9 March at 14:00.", "emailId": "01J0EXAMPLEEMAIL000000000" }],
  "dropped": 0, "messagesRead": 3,
  "leftOut": { "encrypted": 1, "junk": 0, "unreadable": 0, "tooLong": 0 }
}, "c0"]
```

### Assist/findDates

Finds what one message asks for, and the dates in it.

**Arguments**: `emailId` (Id), `timeZone` (String, optional), `accountId` (optional).

`items` is a list of objects, at most 8:

| Name | Type | Description |
|---|---|---|
| `quote` | String | Words of the message, exactly as they stand there. |
| `date` | String\|null | The day in those words, `YYYY-MM-DD`, or with `hasTime` the time, `YYYY-MM-DDThh:mm:ss`, in `timeZone`. Read by the server's own code, not by the model. `null` when there is none, or more than one. |
| `hasTime` | Boolean | Whether `date` has a time. |
| `isUnsure` | Boolean | People use these words for more than one day, such as "next Friday". Ask. |

```json
["Assist/findDates", { "emailId": "01J0EXAMPLEEMAIL000000000", "timeZone": "Europe/Berlin" }, "c0"]
```

```json
["Assist/findDates", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "Model on this server", "isExternal": false, "isCut": false,
  "items": [{ "quote": "Please return the form by 6 March.", "date": "2026-03-06", "hasTime": false, "isUnsure": false }]
}, "c0"]
```

### Assist/translate

Translates one message.

**Arguments**: `emailId` (Id), `language` (String), `accountId` (optional).

| Name | Type | Description |
|---|---|---|
| `text` | String | The subject, an empty line, and the text. |

```json
["Assist/translate", { "emailId": "01J0EXAMPLEEMAIL000000000", "language": "en" }, "c0"]
```

```json
["Assist/translate", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "Model on this server", "isExternal": false, "isCut": false,
  "text": "Swimming pool\n\nThe pool opens on 8 February."
}, "c0"]
```

### Assist/draftReplies

Drafts up to three short replies to one message. It creates no draft and sends nothing.

**Arguments**: `emailId` (Id), `accountId` (optional).

| Name | Type | Description |
|---|---|---|
| `replies` | String[] | One to three. |

```json
["Assist/draftReplies", { "emailId": "01J0EXAMPLEEMAIL000000000" }, "c0"]
```

```json
["Assist/draftReplies", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "Model on this server", "isExternal": false, "isCut": false,
  "replies": ["Thank you, that works.", "I am sorry, I can't come.", "What time does it start?"]
}, "c0"]
```

### Assist/improve

Corrects the spelling and grammar of a text the person wrote.

**Send only what they wrote**, without the quoted message below it. That can come from
encrypted mail, and the server can't tell the two apart.

**Arguments**: `text` (String, at most 20,000 bytes), `accountId` (optional).

| Name | Type | Description |
|---|---|---|
| `text` | String | The whole corrected text. Show what changed, and let the person decide about each change. |

```json
["Assist/improve", { "text": "It are fine." }, "c0"]
```

```json
["Assist/improve", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "Model on this server", "isExternal": false, "isCut": false,
  "text": "It is fine."
}, "c0"]
```

### Assist/search

Turns a question in plain words into a search.

**Arguments**: `text` (String, at most 500 bytes), `timeZone` (String, optional),
`accountId` (optional).

| Name | Type | Description |
|---|---|---|
| `query` | String | A query with Mailroom's own operators, to use as the `text` filter of `Email/query`. Show it, so that the person sees what was searched for and can change it. |

A name in the question becomes the addresses of the contacts with that name. When there are
none, or more than eight, it stays a word to look for, so that no mail is left out silently.

```json
["Assist/search", { "text": "unread mail from Ann since March", "timeZone": "Europe/Berlin" }, "c0"]
```

```json
["Assist/search", {
  "accountId": "01J0EXAMPLEACCOUNT0000000", "provider": "Model on this server", "isExternal": false, "isCut": false,
  "query": "from:ann@example.com after:2026-03-01 is:unread"
}, "c0"]
```

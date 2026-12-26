---
urn: urn:mailroom:assist
stability: experimental
revision: 1
---
# AI help (`urn:mailroom:assist`)

Whether a person uses AI help, and with which language model. The server's operator
sets up the models; a person can only choose among them.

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
`Assist/get` and `Assist/turnOff`, and is refused `Assist/turnOn` (`forbidden`). An API
key is refused all of them: it brings its own model.

All three answer with the same object:

| Name | Type | Description |
|---|---|---|
| `accountId` | String | The caller's account id. |
| `provider` | Object\|null | What the person agreed to: `name`, `host`, `model`, `isExternal` as they were then, and `agreedAt` (UTCDate). `null` when AI help is off. |
| `askAgain` | Boolean | True when `provider` does not count now, because an outside provider's host or model changed since, or it was on the operator's network then. Nothing is sent until the person agrees again. |
| `tokenLimit` | UnsignedInt | The tokens this person may use in any 24 hours. |
| `tokensUsed` | UnsignedInt | The tokens used or reserved in the last 24 hours. |

**Errors** of all three: `accountNotFound` when `accountId` is not the caller's own,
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

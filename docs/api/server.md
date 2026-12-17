---
urn: urn:mailroom:server
stability: stable
revision: 1
---
# Server version (`urn:mailroom:server`)

States the server's release, for display and bug reports **only**. A client
must not branch on it: it reads each capability's `revision` instead (see
[compatibility](compatibility.md)). Advertised in the session's top-level
`capabilities` only, never per account, like `urn:ietf:params:jmap:core`. It
gates no method.

## Revision history

| Revision | Release | Added |
|---|---|---|
| 1 | 2.0.0 | The capability as it stands at 2.0.0. |

## Capability object

| Property | Type | Description |
|---|---|---|
| `version` | String | The release, such as `"2.0.0"`. Empty when the build carries none (a development build). |
| `revision` | UnsignedInt | This capability's revision. |
| `stability` | String | `"stable"`. |

```json
"urn:mailroom:server": { "version": "2.0.0", "revision": 1, "stability": "stable" }
```

## Methods

None.

# Webhooks

A webhook tells another program when mail arrives or changes. Mailroom sends a small signed request to an address you choose, so the program does not have to keep asking.

This page is for the person who writes or sets up the program that receives the requests, called **the receiver** here. The methods to manage webhooks from code are in the [API reference](api/webhooks.md).

## Set one up

1. In Settings, open **AI tools** and then an API key, or create one. The key needs **Read mail**. A webhook never says more than its key may read.
2. Under **Webhooks**, press **Add webhook**. Give it a name and the receiver's address, and choose what it is told.
3. Copy the signing secret into the receiver. Mailroom shows it once.
4. Press **Send a test**. The webhook starts when the receiver accepts the test.

The address must start with `https` and lead to a server on the internet. For a program on your own network, the person who runs Mailroom has to list its host and port in [`MAILROOM_WEBHOOK_PRIVATE_HOSTS`](admin/configuration.md#mail-and-sync). A listed host can also use `http`.

## What arrives

A `POST` with a JSON body:

```json
{
  "type": "mail.received",
  "timestamp": "2026-12-26T09:30:00Z",
  "data": { "emailIds": ["01J0EXAMPLEMESSAGE0000001"] }
}
```

| `type` | When |
|---|---|
| `mail.received` | A message arrived. Drafts, mail you sent and messages older than 2 days are left out. |
| `mail.changed` | A message was moved, labeled or marked, or an older message was added. |
| `mail.deleted` | A message was deleted for good. Not for a key limited to some accounts. |
| `mail.resync` | Changes were missed, because the webhook was off or the receiver was away for a long time. Ask for everything again. `data` is empty. |
| `webhook.test` | You pressed **Send a test**. `data` is empty. |

One request names up to 100 messages. `timestamp` is when Mailroom put the request together, and stays the same when it is sent again.

With **Include the sender and subject**, `mail.received` and `mail.changed` also have `data.emails`, a list of objects with `id`, `from` (`name` and `address`), `subject` and `receivedAt`. This counts against the key's daily limit, as if the key had read the messages, and can take half of it at most. Beyond that, only the ids are sent, so a receiver has to work without `emails`.

The text of a message is never sent. To read it, call the [API](api/README.md) with the key:

```sh
curl https://mail.example.com/jmap \
  -H "Authorization: Bearer mr_…" -H "Content-Type: application/json" \
  -d '{"using": ["urn:ietf:params:jmap:core", "urn:ietf:params:jmap:mail"],
       "methodCalls": [["Email/get", {"ids": ["01J0EXAMPLEMESSAGE0000001"], "properties": ["subject", "preview"]}, "a"]]}'
```

## Check that a request comes from Mailroom

Anyone who learns the address can send something to it. The signature shows that a request comes from Mailroom and was not changed. It follows [Standard Webhooks](https://www.standardwebhooks.com/), which has ready-made libraries for most languages.

| Header | Holds |
|---|---|
| `webhook-id` | The id of this delivery. The same when it is sent again. |
| `webhook-timestamp` | When this attempt was sent, in seconds since 1970. |
| `webhook-signature` | One or more signatures with a space between them, each `v1,` and a base64 value. |

To check a request:

1. Refuse it if `webhook-timestamp` is more than 5 minutes from now. This keeps an old request from being replayed.
2. Join the id, the timestamp and the body **as it arrived** with dots: `id.timestamp.body`.
3. Take the HMAC-SHA256 of that. The key is the part of the secret after `whsec_`, decoded from base64.
4. Accept the request if one of the signatures is the result. Compare in constant time.
5. If you have seen the id before, answer with success and do nothing.

After **New secret**, Mailroom signs with both secrets for 24 hours, so that you can change the receiver without losing a request.

### An example receiver

It needs Python 3 and nothing else. Our tests run this code against a real delivery.

<!-- internal/webhook/docs_test.go runs the next block. -->
```python
import base64, hashlib, hmac, json, os, threading, time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

KEY = base64.b64decode(os.environ["WEBHOOK_SECRET"].removeprefix("whsec_"))
seen = set()  # a real receiver keeps these where a restart does not lose them
lock = threading.Lock()


def is_genuine(headers, body):
    msg_id = headers.get("webhook-id", "")
    sent_at = headers.get("webhook-timestamp", "")
    if not sent_at.isdecimal() or abs(time.time() - int(sent_at)) > 300:
        return False
    signed = f"{msg_id}.{sent_at}.".encode() + body
    expected = "v1," + base64.b64encode(hmac.new(KEY, signed, hashlib.sha256).digest()).decode()
    given = headers.get("webhook-signature", "").split()
    return any(hmac.compare_digest(expected.encode(), g.encode()) for g in given)


class Receiver(BaseHTTPRequestHandler):
    timeout = 10  # seconds a connection may say nothing

    def do_POST(self):
        length = self.headers.get("Content-Length", "")
        if not (length.isdecimal() and int(length) <= 256 * 1024):
            self.send_response(413)
            self.end_headers()
            return
        body = self.rfile.read(int(length))
        if not is_genuine(self.headers, body):
            self.send_response(401)
            self.end_headers()
            return
        # Answer first, within 10 seconds. Do slow work afterwards.
        self.send_response(204)
        self.end_headers()
        with lock:
            if self.headers["webhook-id"] in seen:
                return
            seen.add(self.headers["webhook-id"])
        event = json.loads(body)
        print(event["type"], event["data"].get("emailIds", []), flush=True)


ThreadingHTTPServer(("127.0.0.1", int(os.environ.get("PORT", "8000"))), Receiver).serve_forever()
```

Put it behind a web server that has a certificate.

## When a request is not accepted

Any answer from 200 to 299 within 10 seconds means that the receiver has it. Mailroom does not read what else the answer says.

- **Everything else is tried again** after about 5 seconds, 5 minutes and 30 minutes, then after 2, 5, 10, 14, 20 and 24 hours. If the receiver answers with `Retry-After`, Mailroom waits at least that long, up to a day.
- **After the last attempt, about 3 days later, the webhook is turned off.** Activity lists it, and the key's page says why.
- **An answer of 410 turns it off at once.**
- **Redirects are not followed.** Enter the final address.
- **Requests come in order, one at a time.** The next one waits until the one before was accepted. At least 5 seconds lie between them, or 5 times as long as the receiver took to answer. What happens meanwhile is collected.
- **A request can arrive twice**, for example when its answer was lost. That is what step 5 above is for.
- When a webhook is turned on again, what happened while it was off is not sent. The first request is `mail.resync`.

The key's page lists the last 50 requests of each webhook, for up to 30 days, with what became of them.

## Good to know

- If the receiver changes mail, for example by adding a label, `mail.changed` tells it about its own changes too. Look at what changed before you change it again.
- Suspending the key pauses its webhooks, and nothing is lost if you resume it soon. Revoking the key deletes them.
- Narrowing what the key may read takes effect on the next request.
- A new address needs a new test.

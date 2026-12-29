# Publish an app

**You don't need this page to run Mailroom or to use its app.** It is for people who build a Mailroom app themselves and want to sign in with it.

A server lets an app sign in only when the person who runs the server lists it in `MAILROOM_APP_CLIENTS`. What they list is the address of a small file on your website. Whoever controls that website decides which app may sign in, so keep the website as safe as the server. The reasons for all of this are in [ADR-061](../adr/ADR-061-first-party-app-sign-in-and-device-tokens.md).

You need a website with https and a certificate that phones trust. The examples use `apps.example.com`. How to build and sign the app is in the app's own guide.

## 1. The document

Put one document on the website for each build: one for Android, one for the iPhone. This is `https://apps.example.com/mailroom/android.json`:

```json
{
  "client_id": "https://apps.example.com/mailroom/android.json",
  "client_name": "Mailroom for Android",
  "application_type": "native",
  "redirect_uris": ["https://apps.example.com/mailroom/return"],
  "token_endpoint_auth_method": "none"
}
```

| Field | What it must be |
|---|---|
| `client_id` | The document's own address, exactly |
| `client_name` | The name people see when they approve the app |
| `application_type` | `native` |
| `redirect_uris` | One to ten return addresses, see below |
| `token_endpoint_auth_method` | `none`, or left out |

Send it as `application/json`, without a redirect. It can have up to 16 KiB. Mailroom reads it again at least every hour. When the name or the return addresses change, the person who runs the server sees a notice.

## 2. The return address

After someone approves the app, the browser opens the return address, and the phone hands it to the app. It has to be an https address on the same host as the document, with a path.

On an iPhone this needs iOS 17.4 or later.

**While you develop**, an app can use a scheme of its own instead: the host backward, one slash and a path, such as `com.example.apps:/return`. Any app on the phone can claim such a scheme and take the sign-in, so the server refuses it unless the document's address is also in `MAILROOM_APP_CLIENTS_ALLOW_CUSTOM_SCHEME`. Don't publish an app that way.

## 3. The page behind the return address

Sometimes the phone does not hand the address to the app, for example when the app is not installed. The browser then loads the page from your website, and its address has a sign-in code in it. So the page:

- is sent with `Referrer-Policy: no-referrer`;
- uses nothing from another host: no script, picture, font or style sheet;
- removes the part after the `?` from the address bar;
- does not redirect.

And the web server must not write the part after the `?` to its log.

This page does all it has to:

```html
<!doctype html>
<html lang="en">
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width" />
  <title>Open this in the Mailroom app</title>
  <script>
    history.replaceState(null, '', location.pathname);
  </script>
  <p>Open this in the Mailroom app. If it doesn't open, go back to the app and start signing in again.</p>
</html>
```

With nginx, if the page is the file `return.html`:

```
location = /mailroom/return {
  access_log off;
  default_type text/html;
  add_header Referrer-Policy no-referrer always;
  alias /srv/apps/mailroom/return.html;
}
```

## 4. The file that ties the address to the app

Phones read it from your host when the app is installed. Send it as `application/json`, without a redirect.

**Android:** `/.well-known/assetlinks.json`. The fingerprint is that of the key the app is signed with, in capitals, with a colon after every two characters.

```json
[
  {
    "relation": ["delegate_permission/common.handle_all_urls"],
    "target": {
      "namespace": "android_app",
      "package_name": "com.example.mailroom",
      "sha256_cert_fingerprints": ["AA:BB:…"]
    }
  }
]
```

**iPhone:** `/.well-known/apple-app-site-association`, without an ending. The first part of the id is your team id.

```json
{
  "applinks": {
    "details": [
      {
        "appIDs": ["ABCDE12345.com.example.mailroom"],
        "components": [{ "/": "/mailroom/return" }]
      }
    ]
  }
}
```

## 5. Check it

```
mailroom-admin app-client-check https://apps.example.com/mailroom/android.json
```

It reads the document the way the server does, then the page and the files, and says what is wrong. It needs no database, so it also runs on its own:

```
docker run --rm --entrypoint /mailroom-admin ghcr.io/10thtardis/mailroom:VERSION app-client-check https://apps.example.com/mailroom/android.json
```

It reads the page and does not run it, so also open the return address in a browser once and see that the part after the `?` goes away. Two switches allow what the server allows with its own settings: `--allow-custom-scheme` and `--allow-private` for a website on a private address.

It asks for the page with the code `mailroom-check`. Look for that word in the web server's log. It must not be there.

## 6. Allow the app

The checker prints the line for the server's settings:

```
MAILROOM_APP_CLIENTS=https://apps.example.com/mailroom/android.json#sha256=…&dpop=required
```

- `sha256=` is a pin. Mailroom then refuses the app when the return addresses in the document change, until somebody updates the pin. Run the checker again to get the new one. Leave it out if you want to change them without asking whoever runs the server.
- `dpop=required` lets no phone in without a key of its own.

Restart Mailroom after that.

<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Disposable addresses

A disposable address is one you give to a single shop or site. When it gets unwanted mail, you turn it off, and your real address stays private.

Make one in Settings → **Accounts** → **Disposable addresses**: choose what to make it with, say what it's for, and choose **Make address**.

**On this page:** [Your own domain](#with-your-own-domain) · [A service](#with-a-service) · [Turn off or delete](#turn-one-off-or-delete-it) · [Write from one](#write-from-one)

## With your own domain

You need no service when your mail provider takes in mail for every name at your domain (a catch-all). Add the domain in **Addresses and signatures** if it isn't there, and choose **Any name at** your domain.

Without a domain, choose your address **with a + in it**, such as `you+garden-shop.k7wq2mzd@example.com`. Most providers deliver these to you. Anybody who sees one can also see your real address, so it helps you find out who passed it on, but hides nothing.

## With a service

| Service | Works with | Where to get the key |
|---|---|---|
| **SimpleLogin** | Any mail provider. It belongs to Proton and is part of some Proton plans. | Settings → API Keys |
| **addy.io** | Any mail provider | Settings → API |
| **Fastmail Masked Email** | A Fastmail account | Settings → Privacy & Security, an API token for Masked Email only |
| **Migadu** | A domain at Migadu | My Account → API Keys |

If you run SimpleLogin or addy.io yourself, enter its address as well.

Choose the address you set up at the service under **Address its mail goes to**, so that Mailroom gets the mail.

- Mailroom keeps the key encrypted and never shows it again.
- **Migadu's key can change everything in your Migadu account.** Connect it only if you trust the people who run your Mailroom server.
- Mailroom lists only the addresses it made. Any others stay at the service.
- **Disconnect** makes Mailroom forget the key and its list. The addresses go on working, and you turn them off at the service.

> These services were tested against stand-ins made from their documentation, not with real accounts. If something doesn't work with yours, report it so that it can be fixed.

## Turn one off, or delete it

- **Turn off** stops new mail. SimpleLogin and addy.io don't pass it on. Mail to one that Mailroom still gets, for example at your own domain, goes to Trash. If a message was also sent to another address of yours, it stays in your Inbox.
- **Turn on** lets mail in again.
- **Delete** also deletes the address at the service, for good. At your own domain there is nothing to delete: Mailroom forgets the address, and mail to it comes in again. To keep mail out, turn it off instead.

## Write from one

- **To answer mail you got**, just reply.
- **To write first** from an address at your own domain, Fastmail or Migadu, choose it in **From**. Your mail provider has to allow it. With Fastmail and Migadu, this works when your account in Mailroom also sends through them. If you later move the account to another mail server, or delete the address, you can't send from it any more.
- **To write first through SimpleLogin or addy.io**, choose **Write from it** and enter the other person's address. You get an address to put in **To**, and the service passes your message on. This needs a paid plan there.

## Related

- [Writing and sending](writing.md#choose-the-from-address)
- [Settings map](settings.md)

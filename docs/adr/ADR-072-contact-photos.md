# ADR-072: Contact photos: one small JPEG of our own making, never a link followed

- **Status:** Accepted (2026-12-25).
- **Issue:** #343 (parent #6)
- **Builds on:** ADR-066 (cards, what goes out), ADR-071 (what is worked out when it is read), ADR-041 (merge by tombstone).

## Context

Photos come in cards, as image data in the `PHOTO` line or as a link, and the user may choose one in Mailroom. Harms, worst first:

1. **A hostile image.** Anyone who can write to a shared address book can put one there. It can be huge when decoded, broken on purpose, or not an image at all (SVG runs script).
2. **A link that is followed** tells its owner when and from where the contact was looked at, and lets a card aim the server at an address inside the network.
3. **Damage to the address book:** a good photo on the phone replaced by a small one, or by none.
4. **A photo that says too much.** Pictures from phones carry the place they were taken.

## Decision

### 1. Every photo is made again

- Only JPEG, PNG and GIF **data** is read, told by its first bytes and never by its label. Everything else, SVG and WebP included, is no photo. The browser turns what the user chooses into a JPEG first, so the user can choose anything their browser shows.
- The size in the header is checked **before** anything is decoded: at most 10 MB of data, and at most 24 megapixels (12 for a progressive JPEG and for 16 bits a color) and 16,384 pixels a side. A JPEG may ask for at most 100 passes over the picture: a few bytes ask for one, and each goes over every pixel. One picture is decoded at a time, for at most 20 seconds, and each person has one place in that line. A photo that is the same in a new version of its card is not decoded again.
- The picture is turned upright by its EXIF orientation, scaled to at most 512 pixels a side, put on white where it was transparent, and written as a new JPEG. So nothing of the original file is stored or served: no metadata, no trailing data, no second image.
- The original stays in the sealed card, untouched.

### 2. A link is never followed

`PHOTO` with a link is recorded as a link and shows nothing. The contact's page says that the address book has a link to a photo that Mailroom does not open. There is no setting to open it.

### 3. Where it is kept, and whose it is

- A row in `app.contact_photos`, sealed like a card, and belonging to **a card** or to **a contact** (one chosen in Mailroom). Not a file in the blob store, as #343 first had it: a photo is some tens of kilobytes, and a row goes with its card or contact, is in every backup and needs no cleaning up after.
- **A contact shows the one chosen in Mailroom, else that of its card linked first.** That is worked out when it is read, so merging, separating, linking and deleting a card have no photo to move. A photo the user chose stays theirs when it can't go to the card: a read-only card's photo doesn't take its place.

### 4. What goes out

- A photo chosen in Mailroom goes to the contact's card, as an edit like the others: `If-Match`, a fresh read, only the `PHOTO` lines replaced. **Once it is there, the card's is the contact's photo**, so a newer one from the phone shows.
- If the phone changed the photo meanwhile, the phone's stays and the edit is listed as lost, as for a name.
- **A photo is sent only when the user chose or removed one.** Mailroom's small copy of a card's own photo is never written back over it.
- "Add to address book…" takes a photo chosen in Mailroom along. So does one that stayed with the contact when its card or address book was let go: it is the contact's own by then, like the phone numbers that stayed.
- Without a card, or with one that can't be changed, it stays in Mailroom.

### 5. The API

- `photo` on Contact: `null`, or an object with `blobId` and `source` (`mailroom` or `addressBook`), and `photoIsLink`. The bytes come from the download route, always as `image/jpeg` with the headers of other downloads.
- `Contact/set` takes `photo` as the `blobId` of an upload, or `null` to remove it.
- For a person and their app. API keys and AI assistants get neither the property nor the bytes: a face is not needed to sort mail.

### 6. Where it shows

On the contact's page, in the contacts list and on the sender's card. In the message list it is a setting, **Show photos in the message list**, off until it is turned on: it takes room from the sender's name. Only a sender with a photo gets one, with no letter or empty circle for the others.

A photo proves nothing about who sent a message, and a familiar face argues against a warning. So:

- It shows beside the address, never instead of it, and only where the address belongs to that contact.
- On the sender's card none shows when Mailroom warns about the sender or their checks failed.
- **In the message list one shows only when the sender's domain was vouched for as the message arrived**, by a trusted server's DMARC pass or Mailroom's own DKIM check. The list knows no warnings of a message that was never opened, and that is when the user decides whether to open it. The answer is stored with the message (`messages.from_verified`, `Email.fromVerified`), and `mailroom-admin backfill-from-verified` fills it in for older mail. A server that verifies nothing therefore shows no photos there.
- In Junk none shows, nor for a message in Junk that a search finds.

This leaves the person who can write to a shared address book and gives their own address a colleague's name and photo. Their name shows in the same way, and the address is on the sender's card.

## Alternatives considered

- **Serve the original with a safe content type.** Browsers' decoders are attacked through images, and the metadata would go along.
- **Fetch links through the image proxy.** The proxy protects the reader's address. It can't hide that the photo was asked for, and a card's link is as good as a tracking pixel for one person.
- **Read WebP and HEIC on the server.** Two more decoders for hostile input, for formats address books do not use.

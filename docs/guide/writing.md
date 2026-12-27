<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Writing and sending

How to compose, reply, send later and undo a send.

**On this page:** [Compose](#compose-a-message) · [Modes](#rich-plain-and-markdown) · [From address](#choose-the-from-address) · [Reply and forward](#reply-reply-all-and-forward) · [Drafts](#drafts) · [Sending options](#sending-options) · [Signatures and templates](#signatures-and-templates) · [Contacts](#recipients) · [Images and attachments](#images-and-attachments)

## Compose a message

Choose **Compose** (key `c`). Fill in **To**, **Subject** and **Message**. **Add Cc** and **Add Bcc** reveal those fields. Send with **Send** or **Ctrl/⌘+Enter**.

Spell checking uses your browser's own.

## Rich, plain and Markdown

Above the message box, the button **Plain text** (or **Rich text**) switches modes.

- **Rich text** has a toolbar that is always one row: **Text style** (font and size), **Bold**, **Italic**, **Underline**, bulleted and numbered lists, quote and link, then **More**.
  - **More** holds strikethrough, code, subscript, superscript, picture, **Insert table**, **Clear formatting**, undo and redo, text and highlight colors, indent and outdent, and code block.
  - While your cursor is in a table, a **Table** section appears at the end of **More**, with the row, column and delete tools.
  - On a narrow screen, the controls that do not fit move into **More**, starting from the right. Their keyboard shortcuts still work.
- **Plain text** sends exactly what you type.
- In plain text mode, check **Markdown** to write with simple markup (`**bold**`, `# heading`, lists, links, quotes, code). The recipient gets a formatted version and a plain-text copy. Only web and `mailto:` links are made clickable.

## Choose the From address

The **From** line picks the address you send as. Mailroom suggests one: the address the person wrote to when you reply, otherwise your primary address. Choose **Change** to pick another, including a catch-all address at your domain (you can send as any address there, if your provider allows it).

Settings → **Accounts** → **Addresses and signatures** lists your addresses in the order Mailroom prefers them. Each is marked primary, catch-all or disabled; a disabled address cannot send.

## Reply, reply all and forward

| Action | Button | Key |
|---|---|---|
| Reply | **Reply** | `r` |
| Reply to everyone | **Reply all** | `a` |
| Forward | **Forward** | `f` |
| Forward as an attached file | **Forward as attachment** | `Shift+F` |

The reply is sent from the address the original was sent to, so replies keep coming back to the same place.

**A reply or forward keeps the original exactly as it arrived.** Below the box you type in, Mailroom shows the original message, read-only, the way the reading pane shows it. When you send, Mailroom adds the original to your message from its own stored copy: your words first, then who wrote it and when, then the message with its layout, pictures and styles. Scripts and other active content are removed, and pictures from the web stay as the sender wrote them, so they load in the recipient's mail app and never through Mailroom. Nothing is cut. The original stays as it is; you cannot edit inside it. Choose **Remove the original** to send only your own words. If the original is too large to send, Mailroom says so and suggests **Forward as attachment**. If Mailroom cannot be sure the original's formatting is safe, it says so and does not send quietly: choose **Forward as attachment instead**, or **Send the original as plain text**. An encrypted message is still quoted as plain text in the box you type in.

**Forward as attachment** opens a new message with the subject `Fwd: …`, an empty body for your own note, and the original attached unchanged as a `.eml` file. Choose it when the original must arrive exactly as it was received. It is in the message's **More** menu, beside **Forward**.

## Drafts

Drafts save by themselves. The footer shows "Saving…", then "Saved a moment ago" (just "Saved" on a narrow screen).

- Find them in **Drafts**. **Discard** deletes one.
- **Send**, **Send later…**, the save status and **Discard** stay on one line at every width.
- Offline, the footer says "this draft is saved and will sync when you reconnect".

## Sending options

- **Undo send.** After you send, a notice offers **Undo send** for a few seconds (10 by default; your operator can change it). Until then the message waits in the **Outbox**, where you can also choose **Send now** or **Cancel**.
- **Send later…** (a clock icon on a narrow screen, with the same name) schedules a message: pick a time such as **Tomorrow**, or **Pick a date and time**. It can be at most 30 days ahead. It waits in the Outbox as "Scheduled".
- **Send & archive** appears when you reply or forward. It sends, then archives the conversation once the message has gone (`Ctrl/⌘+Shift+Enter`).
- If a message cannot be delivered, the Outbox says **Not sent — the mail server refused it** and shows the reason. The draft is still in **Drafts**; fix it and send again.

Offline, a message is saved and sent when you reconnect.

## Signatures and templates

Create them in Settings → **Accounts** → **Addresses and signatures**.

- A **signature** is added below your text. Mark one **Use this one automatically** to have it added to every message, and bind it to an address so it is used only when you send from that address.
- A **template** is a whole message to start from. **Insert template** appears only before you start writing.
- Use **Insert signature** in the composer to add a different signature.

## Recipients

As you type in **To**, Mailroom suggests people from your contacts and the people you write to. A chip shows whether you hold an encryption key for them ("key held" or "no key"). Choosing a chip lets you open the contact or add them to your contacts.

To write to a [contact group](contacts-and-calendar.md#contact-groups), type its name and choose it. Everyone in it becomes a chip at once, and you can remove any of them. With more than 20 people in To and Cc, Mailroom suggests moving the group to **Bcc**, where nobody sees who else got the message.

## Images and attachments

- **Attach files**, or drag files onto the message ("Drop files here to attach").
- In rich text, **Insert image** puts a picture in the text. Pictures copied from the web are left out ("attach them instead").
- A file Mailroom withheld cannot be forwarded until you release it.

## Related

- [Encryption (PGP)](encryption.md): the **Encrypt** switch in the composer.
- [Contacts and calendar](contacts-and-calendar.md)
- [Keyboard shortcuts](keyboard-shortcuts.md)

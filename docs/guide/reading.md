<!-- SPDX-License-Identifier: AGPL-3.0-only -->
# Reading mail safely

What Mailroom does to protect you when you open a message, and what you can decide yourself.

**On this page:** [The toolbar](#the-toolbar) · [Remote images](#remote-images) · [Tracking pixels](#tracking-pixels) · [Sender warnings](#sender-warnings) · [Read receipts](#read-receipts) · [The sender card](#the-sender-card) · [Attachments](#attachments) · [Unsubscribe](#unsubscribe) · [View the source](#view-the-source)

![Reading a message in the dark theme, with a warning that the sender claims your own domain](../images/reading-dark.png)

Message HTML is cleaned on the server and shown in a sandbox, so a message cannot run code on your device.

## The toolbar

The toolbar above an open message always has the same buttons, in the same order:

| Button | Does |
|---|---|
| **Archive** | Archives the conversation. In Junk it is **Not junk** instead. |
| **Star** | Stars it, so it waits on the Starred page. **Unstar** takes it off. |
| **Snooze** | Hides it until a time you choose. |
| **Reply** / **Reply all** | Starts a reply. |
| **Mark as important** / **Not important** | Moves it above or below the line. The current choice shows as pressed. |
| **More** | Everything else, listed below. |

**More** holds the same items every time, at every width: **Mute conversation**, **Mark as junk**, **Forward**, **Delete**, **Pin**, **Label…**, **Re-file…** (when you have areas), **Create a rule from this message…**, **Print** and **View source…**. A message Mailroom still has a question about also has **Does not need sorting**.

**In a narrow pane**, the buttons turn into icons instead of moving elsewhere. Hold the pointer over an icon to see its name.

**On a phone** (or a window 740 px wide or less), the toolbar sits at the bottom of the screen with the same buttons as icons, then **More**. Screen readers read each icon's name.

## Reading offline

Mail you opened recently, and mail that arrived while Mailroom was open, is kept on this device so it can be read after a reload with no connection. The page says "Offline: showing mail saved on this device"; what you do meanwhile is queued and sent when you are back. An encrypted message is not kept readable: it says to open it online. See [Settings](settings.md#this-device).

## Remote images

Many emails load pictures from the internet. Doing so tells the sender you opened the message. Mailroom blocks them and shows "Remote images in this message were blocked."

- Choose **Show remote content** to load them for this message. They load through your own server, so the sender learns that you opened it but not where you are.
- Choose **Always allow this sender** to load images from that sender from now on. **Always allow anyone at** the domain is broader, so it also covers senders you have not seen yet.
- To undo, choose **Stop allowing** on the message, or go to Settings → **Privacy and security** → **Reading and safety**, where **Senders whose images load** lists everything you have allowed. The sender card's **Images** button does the same for one sender (see [The sender card](#the-sender-card)).

## Tracking pixels

A tracking pixel is a hidden one-pixel image that reports when you read a message. Mailroom blocks them even when you allow images, and says so: "2 tracking pixels were blocked."

## Sender warnings

Mailroom checks whether a message really came from who it claims. A warning appears above the message.

| Warning | What it means | What to do |
|---|---|---|
| "This message failed a sender check" | The sender's address, signature or domain policy check failed. | Be careful with links and attachments; confirm another way. |
| "Nothing vouched for this message's sender" | Nothing proves who sent it. | Same. |
| "This message claims to be from … one of your own domains" | Someone is pretending to be you or your organization. | Do not click anything. |
| "closely resembles … a domain you correspond with" | A look-alike domain (for example one letter different). | Check the real address. |
| "written in an internationalized form" | The domain uses unusual characters that can imitate another. | Check the real address. |
| "names more than one sender" | The sender shown may not be the one that was checked. | Be careful. |
| "Verified by Mailroom (DKIM, …)" | Your provider did not check, so Mailroom did, and it matched. | None needed. |

Messages with a warning are never sorted into an area by [learned sorting](sorting.md#learned-sorting).

## Read receipts

Some senders ask to be told when you open their message. A read receipt tells them you did, so Mailroom never sends one by itself.

- **Choose what happens:** Settings → **Privacy and security** → **Reading and safety**. Or search Settings for "read receipt".
  - **Never** (the default): no question, and nothing is sent.
  - **Ask me each time:** a message that asks shows "Sender asked for a read receipt" with **Send** and **Don't send**. Nothing is sent until you press **Send**, and either answer stops the question on every device.
- **Never offered** for junk, trashed messages, or a request that looks suspicious (a receipt address that isn't the sender's).
- **The choice is kept in this browser.** Set it on each device you use.
- **Asking for one:** the composer has **Request a read receipt**, off for every new message. When the recipient's mail app answers, the sent message shows who read it and when.

## The sender card

Click or tap a sender's name to open their card. It is a small card that fits on one screen, even a short one, and has four parts:

1. **The sender**: their photo if you have one, their name (a link to their contact page if you have saved them) and their address. No photo shows when Mailroom warns about the sender.
2. **One row of short actions**:
   - **Images** always loads pictures from this address (press it again to stop).
   - **VIP** adds them to your VIPs.
   - **Block** asks where their new mail should go (Junk or Trash) and whether to move what is already here. It becomes **Unblock** once blocked.
   - **Contact** adds them to your contacts, or opens their page if they are already saved.
   - **More** (**⋯**) holds **Move all from … to…**, **Create a rule from this message…**, the address of yours they write to and why the message was ranked where it was.
3. **Area**: where this sender's mail goes and who put it there (for example "Primary, by learned sorting"), with **Change area** to file this message elsewhere.
4. **Learned sorting**: what Mailroom has learned about the sender, with **Forget this sender** and the trust switch. See [Learned sorting](sorting.md#learned-sorting).

On a phone the card is a sheet that slides up from the bottom, and the menus it opens appear along the bottom of the screen so they are never cut off. Press `Esc`, or drag the sheet down, to close it.

## Attachments

Every attachment is scanned for viruses before you can open it. Attachments on old mail are checked again, against today's virus database, when you open the message or download a file. If the scanner is unavailable the earlier result is used and the check retries later.

### Withheld files

A file the scanner flagged, or could not check (often because it is password-protected or encrypted), is **Withheld**. You see why: "The scanner flagged this file as malware" or "The scanner could not check this file". It cannot be opened, saved or forwarded.

If you are certain what it is, choose **Release**; for a flagged file Mailroom asks once more, and you choose **Release anyway**. The same two words are on the attachment and in the viewer. Releasing applies to every copy of the same file, now and later.

> **Important:** A flagged file is a real risk to the device that opens it. Release only files you know and trust.

### The risky-file question

Some files can run programs: programs, scripts, installers, documents with macros, shortcuts and disk images. Before they download Mailroom asks, for example "This is a program file. Only open it if you expected it from someone you trust." Choose **Cancel** (the default) or **Download anyway**. Mailroom also catches files disguised to look harmless, such as `invoice.pdf.exe`.

### The viewer

Choose an attachment to open it in the built-in viewer. It previews images, PDFs, plain text, and the text of Word, Excel and PowerPoint documents (`.docx`, `.xlsx`, `.pptx`) and their OpenDocument equivalents (`.odt`, `.ods`, `.odp`), with **Download**, **Open in a tab**, **Forward** and the arrows to step through the files on the message. Types it cannot preview say "No preview for this type yet": download them instead.

A document preview shows **text only**. Formatting, images and embedded objects are not shown, and a spreadsheet lists each sheet by name with its cell text as stored. Mailroom never opens the document itself in a program, so macros never run. Some documents cannot be previewed, and the viewer says why in plain words: the document contains macros, is password-protected, is an older binary format (`.doc`, `.xls`, `.ppt`), is not the kind of file its name says, is damaged, or is too large or has too much text. Download is still available for each of those, except a held attachment, which must be released first.

## Unsubscribe

**Unsubscribe** appears on messages that say how to stop them. Choose it to see the ways that message offers:

- **One click.** Mailroom names the sender and the website, and asks. Choose **Unsubscribe** and it sends one request for you, then says whether the sender accepted, refused or didn't answer. This appears only when the message carries a signature that covers the unsubscribe address.
- **Open** the sender's website in your browser.
- **Email** the sender's unsubscribe address, from your own address.

Unsubscribing tells the sender that your address is in use. For mail you never asked for, **Block** or **Mark as junk** tells them nothing.

If you ask the same sender again within a day, Mailroom says what happened last time first. Your requests are listed in Settings → **Privacy and security** → **Activity**. Rules, assistants and API keys can't send one.

## View the source

To see the raw message, choose **More** → **View source…**. The **Source** tab shows the whole message as plain text, never rendered. The **Headers** tab lists every header. Use **Copy** or **Download .eml**. Large messages are shown shortened, and the .eml has all of it.

## Related

- [Encryption (PGP)](encryption.md)
- [Frequently asked questions](faq.md)
- [Settings map](settings.md)

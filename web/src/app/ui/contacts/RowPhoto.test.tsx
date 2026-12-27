// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Where a sender's photo shows, and where it must not (#343, ADR-072 section 6): it
// says "you know them", so it never stands beside a warning, nor in Junk.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Contact, Email } from "@mailroom/client-core/jmap";
import { MailStore, effectiveEmail } from "@mailroom/client-core/sync";
import { settle } from "../../../testing/settle";
import { connectRowPhotos, setRowPhotos } from "../../rowPhotos";

const store = new MailStore(null);
const ann = { id: "C", displayName: "Ann", addresses: [{ address: "ann@example.com", reachedMeAt: null }], isSaved: true, isVip: false, photo: { blobId: "photo-1", source: "mailroom" } } as Contact;
vi.mock("../../state", () => ({
  useApp: () => ({ client: { blobUrl: (id: string) => "/d/" + id, contactForAddress: async () => ann }, actions: { learnedSender: async () => null }, sync: {}, store, pushToast: () => 1, offerUndo: () => undefined }),
  useMailState: () => store.getState(),
}));
vi.mock("../shellContext", () => ({ useShell: () => ({}) }));
vi.mock("../useMediaQuery", async (orig) => ({ ...(await orig<object>()), useMediaQuery: () => false }));

import { DeskRow } from "../desk/DeskRow";
import { MessageList } from "../MessageList";
import { SenderPopover } from "../pane/SenderPopover";

const warned = { senderWarnings: [{ kind: "selfSpoof", domain: "example.com" }] };
const failed = { authResults: { present: true, dmarc: ["fail"], spf: ["fail"], dkim: ["fail"] } };

function email(more: object = {}): NonNullable<ReturnType<typeof effectiveEmail>> {
  store.putEmails([
    { id: "m", blobId: "b", threadId: "t", mailboxIds: {}, keywords: {}, labelIds: {}, size: 1, receivedAt: "2026-10-01T00:00:00Z", subject: "Hi", preview: "", from: [{ name: "Ann", email: "Ann@example.com" }], hasAttachment: false, senderWarnings: null, authResults: null, fromVerified: true, ...more } as unknown as Email,
  ]);
  return effectiveEmail(store.getState(), "m")!;
}

let host: HTMLElement;
let root: Root;
beforeEach(async () => {
  store.setSession({ capabilities: {} } as never, "U");
  host = document.createElement("div");
  document.body.replaceChildren(host);
  root = createRoot(host);
  connectRowPhotos(async () => new Map([["ann@example.com", "photo-1"]]));
  setRowPhotos(true);
  await settle();
});
afterEach(() => {
  flushSync(() => root.unmount());
  setRowPhotos(false);
  connectRowPhotos(null);
});
const photos = (): number => host.ownerDocument.querySelectorAll("img.contact-photo").length;

describe("a sender's photo", () => {
  const no = (): undefined => undefined;
  it("shows on an Inbox row, but not beside a warning, and not when it is off", async () => {
    const show = (more?: object): void =>
      flushSync(() => root.render(<DeskRow email={email(more)} selected={false} isCursor={false} isOpen={false} threadCount={null} account={null} queued={false} now={0} onOpen={no} onToggleSelect={no} />));
    show();
    expect(photos()).toBe(1);
    show(warned);
    expect(photos()).toBe(0);
    // Not opened yet, so nothing is known of a warning.
    for (const more of [{ fromVerified: false }, { fromVerified: undefined }, failed]) {
      show({ senderWarnings: undefined, ...more });
      expect(photos()).toBe(0);
    }
    show();
    setRowPhotos(false);
    await settle();
    expect(photos()).toBe(0);
  });

  it("shows in the message list, but not beside a warning, and not in Junk", () => {
    const show = (more?: object, junk = false): void => {
      email(more);
      const props = { ids: ["m"], selected: new Set(), cursor: null, openId: null, inTrash: false, inJunk: junk, inSnoozed: false, allMatchingCount: 0, showPriorityBuckets: false, inNeedsCategory: false, queueLayout: null, groupOutcomes: [], areaTargets: [], nextBatch: null } as unknown as React.ComponentProps<typeof MessageList>;
      flushSync(() => root.render(<MessageList {...props} />));
    };
    show();
    expect(photos()).toBe(1);
    show(warned);
    expect(photos()).toBe(0);
    show({ fromVerified: false, senderWarnings: undefined, authResults: undefined });
    expect(photos()).toBe(0);
    show({}, true);
    expect(photos()).toBe(0);
    // Found by a search, whose view is not Junk.
    show({ keywords: { $junk: true } });
    expect(photos()).toBe(0);
  });

  it("shows on the sender's card, but not when the message may not be from them", async () => {
    const show = async (more?: object): Promise<void> => {
      flushSync(() => root.render(<SenderPopover key={JSON.stringify(more ?? {})} email={email(more)} />));
      flushSync(() => host.querySelector<HTMLElement>("button.message-from-button")?.click());
      await settle();
      await settle();
      expect(document.querySelector(".sender-popover-name")).not.toBeNull();
    };
    setRowPhotos(false); // the card shows it in any case
    await show();
    expect(photos()).toBe(1);
    await show(warned);
    expect(photos()).toBe(0);
    await show(failed);
    expect(photos()).toBe(0);
  });
});

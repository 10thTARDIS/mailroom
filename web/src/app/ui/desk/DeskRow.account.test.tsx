// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE ACCOUNT IS NOT A DOT (#658). It was one, in nearly the blue of the unread dot, so
// an unread message had two and a read one seemed to be unread.

import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Email } from "@mailroom/client-core/jmap";
import { MailStore, effectiveEmail } from "@mailroom/client-core/sync";
import type { EffectiveEmail } from "@mailroom/client-core/sync";
import { DeskRow } from "./DeskRow";
import type { RowAccount } from "./DeskRow";

function row(read: boolean): EffectiveEmail {
  const store = new MailStore(null);
  store.putEmails([
    {
      id: "m1",
      blobId: "b",
      threadId: "t",
      mailboxIds: {},
      keywords: read ? { $seen: true } : {},
      size: 1,
      receivedAt: "2026-10-01T00:00:00Z",
      subject: "Disk usage above 90% on host-3",
      preview: "Alert fired at 14:02",
      from: [{ name: "Monitoring", email: "alerts@example.com" }],
      hasAttachment: false,
    } as Email,
  ]);
  const e = effectiveEmail(store.getState(), "m1");
  if (!e) throw new Error("no effective email");
  return e;
}

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});
function draw(read: boolean, account: RowAccount | null): void {
  flushSync(() =>
    root.render(
      <DeskRow email={row(read)} selected={false} isCursor={false} isOpen={false} threadCount={null} account={account}
        queued={false} now={Date.parse("2026-10-02T00:00:00Z")} onOpen={() => {}} onToggleSelect={() => {}} />,
    ),
  );
}

describe("a row's account", () => {
  it.each([true, false])("is a bar with the account's name, and no dot (read: %s)", (read) => {
    draw(read, { name: "Work", tone: "1", color: null });
    expect(host.querySelector(".desk-row")!.classList.contains("is-unread")).toBe(!read);
    expect(host.querySelector('[class*="-dot"]')).toBeNull();
    const bar = host.querySelector<HTMLElement>(".desk-acct-bar.is-acct-1")!;
    expect([bar.getAttribute("role"), bar.getAttribute("aria-label"), bar.title]).toEqual(["img", "Work", "Work"]);
    expect(bar.style.color).toBe("");
  });

  it("has the color the person chose", () => {
    draw(true, { name: "Work", tone: "2", color: "#aa3366" });
    expect(host.querySelector<HTMLElement>(".desk-acct-bar")!.style.color).toBe("rgb(170, 51, 102)");
  });

  it("is not there without an account to show", () => {
    draw(false, null);
    expect(host.querySelector(".desk-acct-bar")).toBeNull();
  });
});

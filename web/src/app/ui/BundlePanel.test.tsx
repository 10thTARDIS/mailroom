// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// "Bundle mail like this" and "Stop bundling" in the message view (ADR-065):
// pick a bundle or make one, add the member, then ask "Move the N earlier
// messages too?" with the count from the server, and move carrying that count.
// A stale count moves nothing and asks again with the new one.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Area, AreaMemberMovePreview, Email } from "@mailroom/client-core/jmap";
import { MailStore, effectiveEmail } from "@mailroom/client-core/sync";
import type { EffectiveEmail, MailState } from "@mailroom/client-core/sync";

let state: MailState;
const preview = vi.fn();
const moveMemberMail = vi.fn();
const setBundleMember = vi.fn();
const createBundle = vi.fn();
const pushToast = vi.fn();
vi.mock("../state", () => ({
  useApp: () => ({
    actions: { previewMemberMove: preview, moveMemberMail, setBundleMember, createBundle },
    pushToast,
  }),
  useMailState: () => state,
}));

import { BundlePanel } from "./BundlePanel";

function area(over: Partial<Area> = {}): Area {
  return {
    id: "A1",
    name: "Newsletters",
    position: 0,
    labelId: "L1",
    tabs: [],
    labelIds: [],
    autoArchive: true,
    autoArchiveDays: null,
    hiddenFromRail: false,
    presentation: "bundle",
    notify: false,
    members: [],
    ...over,
  };
}

function plan(over: Partial<AreaMemberMovePreview> = {}): AreaMemberMovePreview {
  return {
    accountId: "U",
    areaId: "A1",
    member: { kind: "address", key: "news@example.com" },
    total: 34,
    considered: 34,
    capped: false,
    move: 34,
    alreadyThere: 0,
    contestedByUser: 0,
    contestedByRule: 0,
    contestedOther: 0,
    ...over,
  };
}

let root: Root;
let host: HTMLElement;
let email: EffectiveEmail;

function mount(areas: Area[], listId: string | null = null): void {
  const store = new MailStore(null);
  store.putAreas(areas, true);
  store.putEmails([
    {
      id: "m1",
      blobId: "b",
      threadId: "t",
      mailboxIds: {},
      keywords: {},
      size: 1,
      receivedAt: "2026-12-01T00:00:00Z",
      subject: "Weekly",
      preview: "",
      from: [{ name: "News", email: "News@Example.com" }],
      hasAttachment: false,
      listId,
    } as Email,
  ]);
  state = store.getState();
  const e = effectiveEmail(state, "m1");
  if (!e) throw new Error("no email");
  email = e;
  flushSync(() => root.render(<BundlePanel email={email} />));
}

const tick = async (): Promise<void> => {
  await new Promise((r) => setTimeout(r, 0));
  await new Promise((r) => setTimeout(r, 0));
};
const click = (el: Element | null | undefined): void => {
  if (!el) throw new Error("nothing to click");
  flushSync(() => (el as HTMLElement).click());
};
const buttonByText = (text: string): HTMLButtonElement => {
  const b = [...host.querySelectorAll("button")].find((x) => x.textContent === text);
  if (!b) throw new Error(`no button ${text}; have ${host.textContent}`);
  return b as HTMLButtonElement;
};

beforeEach(() => {
  for (const f of [preview, moveMemberMail, setBundleMember, createBundle, pushToast]) f.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("BundlePanel", () => {
  it("offers Bundle mail like this for a sender that is not in a bundle", () => {
    mount([area()]);
    expect(buttonByText("Bundle mail like this")).toBeTruthy();
    expect(host.textContent).not.toContain("Stop bundling");
  });

  it("offers Stop bundling, naming the bundle, for a member; the stored member is removed", async () => {
    mount([area({ members: [{ kind: "address", key: "news@example.com" }] })]);
    expect(host.textContent).toContain("goes to the Newsletters bundle");
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    click(buttonByText("Stop bundling"));
    await tick();
    expect(setBundleMember).toHaveBeenCalledWith("A1", { kind: "address", key: "news@example.com" }, false);
  });

  it("keys a list message by its list, not its address", async () => {
    mount([area()], "Weekly <News.Example.com>");
    click(buttonByText("Bundle mail like this"));
    flushSync(() => {});
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    preview.mockResolvedValue(plan({ move: 0 }));
    click(buttonByText("Add to bundle"));
    await tick();
    expect(setBundleMember).toHaveBeenCalledWith("A1", { kind: "list", key: "news.example.com" }, true);
  });

  it("adds the member, then asks to move the earlier messages with the server's count, and moves carrying it", async () => {
    mount([area()]);
    click(buttonByText("Bundle mail like this"));
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    preview.mockResolvedValue(plan());
    click(buttonByText("Add to bundle"));
    await tick();
    expect(setBundleMember).toHaveBeenCalledWith("A1", { kind: "address", key: "news@example.com" }, true);
    expect(host.textContent).toContain("Move the 34 earlier messages too?");

    moveMemberMail.mockResolvedValue({ result: { ...plan(), moved: 34, alreadyDone: 0 }, stale: false });
    click(buttonByText("Move 34 messages"));
    await tick();
    expect(moveMemberMail).toHaveBeenCalledWith("A1", { kind: "address", key: "news@example.com" }, 34);
    expect(pushToast).toHaveBeenLastCalledWith(
      expect.objectContaining({ message: "Moved 34 messages into the Newsletters bundle." }),
    );
  });

  it("says nothing moved and asks again when the count is stale", async () => {
    mount([area()]);
    click(buttonByText("Bundle mail like this"));
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    preview.mockResolvedValueOnce(plan()).mockResolvedValueOnce(plan({ move: 36, total: 36 }));
    click(buttonByText("Add to bundle"));
    await tick();
    moveMemberMail.mockResolvedValue({ result: null, stale: true });
    click(buttonByText("Move 34 messages"));
    await tick();
    expect(host.textContent).toContain("so nothing moved");
    expect(host.textContent).toContain("Move the 36 earlier messages too?");
    // The second ask carries the NEW count, not the old one.
    moveMemberMail.mockResolvedValue({ result: { ...plan(), moved: 36, alreadyDone: 0 }, stale: false });
    click(buttonByText("Move 36 messages"));
    await tick();
    expect(moveMemberMail).toHaveBeenLastCalledWith("A1", expect.anything(), 36);
  });

  it("does not ask when there is nothing to move, and Not now moves nothing", async () => {
    mount([area()]);
    click(buttonByText("Bundle mail like this"));
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    preview.mockResolvedValue(plan({ move: 0 }));
    click(buttonByText("Add to bundle"));
    await tick();
    expect(host.textContent).not.toContain("earlier");

    preview.mockResolvedValue(plan());
    click(buttonByText("Bundle mail like this"));
    click(buttonByText("Add to bundle"));
    await tick();
    click(buttonByText("Not now"));
    expect(moveMemberMail).not.toHaveBeenCalled();
  });

  it("makes a new bundle holding the member when none is picked", async () => {
    mount([]);
    click(buttonByText("Bundle mail like this"));
    const input = host.querySelector("input[type=text]") as HTMLInputElement;
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    flushSync(() => {
      setter?.call(input, "Shopping");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    createBundle.mockResolvedValue({ ok: true, refusal: null, area: area({ id: "A2", name: "Shopping" }) });
    preview.mockResolvedValue(plan({ move: 0 }));
    click(buttonByText("Add to bundle"));
    await tick();
    expect(createBundle).toHaveBeenCalledWith("Shopping", { kind: "address", key: "news@example.com" });
  });

  it("shows a refusal in plain words and stays on the form", async () => {
    mount([area()]);
    click(buttonByText("Bundle mail like this"));
    setBundleMember.mockResolvedValue({
      ok: false,
      refusal: "Refused: store: member already belongs to another bundle",
    });
    click(buttonByText("Add to bundle"));
    await tick();
    expect(host.querySelector("[role=alert]")?.textContent).toBe("That sender or list is already in another bundle.");
    expect(preview).not.toHaveBeenCalled();
  });
});

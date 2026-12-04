// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The Server filters part (#29). The server is a stand-in that records what it
// was asked. Pinned: a list renders whole (nothing hidden); filters and
// conditions add, remove and reorder; the header-name field exists only for
// "Another header"; a new Move ticks Stop; Save sends the whole ordered list;
// the status sentences render; refusals show beside Save; Check calls /check.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { ServerFilter, ServerFilters } from "../../../../core/jmap/types";

function filter(over: Partial<ServerFilter> = {}): ServerFilter {
  return {
    id: "F1", name: "News", isEnabled: true, match: "all",
    conditions: [{ field: "from", headerName: "", op: "contains", value: "news@example.com" }],
    actions: [{ type: "move", mailboxId: "M1" }, { type: "stop" }], needsFolder: false, ...over,
  };
}
function obj(over: Partial<ServerFilters> = {}): ServerFilters {
  return {
    id: "A1", accountName: "Main", isSupported: true, filters: [filter()], serverState: "active", serverDetail: "",
    checkedAt: null, legacyScriptKept: false, script: "# Filter 1\nstop;\n", ...over,
  };
}

let list: ServerFilters[] | null = [];
const serverFiltersGet = vi.fn(async () => list);
const serverFiltersCheck = vi.fn(async (_id: string): Promise<ServerFilters | null> => null);
const serverFiltersSet = vi.fn(
  async (_id: string, _f: ServerFilter[]): Promise<{ ok: true; value: ServerFilters } | { ok: false; error: string }> => ({
    ok: true,
    value: obj(),
  }),
);
const mailboxes = {
  M1: { id: "M1", accountId: "A1", name: "News folder" },
  M2: { id: "M2", accountId: "A1", name: "Receipts" },
  X1: { id: "X1", accountId: "OTHER", name: "Elsewhere" },
};

vi.mock("../../../state", () => ({
  useApp: () => ({
    client: {
      serverFiltersGet, serverFiltersCheck, serverFiltersSet,
      serverFiltersCapability: () => ({ maxFilters: 100, maxConditions: 10 }),
    },
  }),
  useMailState: () => ({ accountId: "U1", mailboxes }),
}));

import { ServerFiltersBody, isQuoted } from "./ServerFiltersRow";

const settle = (): Promise<void> => new Promise((r) => setTimeout(r, 0));
let host: HTMLDivElement;
let root: Root;

async function mount(): Promise<void> {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  flushSync(() => root.render(<ServerFiltersBody />));
  for (let i = 0; i < 4; i++) await settle();
}
async function flush(): Promise<void> {
  for (let i = 0; i < 4; i++) await settle();
}

function setValue(el: HTMLInputElement, value: string): void {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set?.call(el, value);
  flushSync(() => el.dispatchEvent(new Event("input", { bubbles: true })));
}
function setSelect(el: HTMLSelectElement, value: string): void {
  Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")?.set?.call(el, value);
  flushSync(() => el.dispatchEvent(new Event("change", { bubbles: true })));
}
function button(name: string | RegExp): HTMLButtonElement {
  const b = [...host.querySelectorAll("button")].find((x) =>
    typeof name === "string" ? x.textContent === name : name.test(x.textContent ?? ""),
  );
  if (!b) throw new Error(`no button ${String(name)}`);
  return b as HTMLButtonElement;
}
function click(el: HTMLElement): void {
  flushSync(() => el.click());
}
const byAria = (label: string): HTMLElement => {
  const e = host.querySelector(`[aria-label="${label}"]`);
  if (!e) throw new Error(`no [aria-label=${label}]`);
  return e as HTMLElement;
};
function checkbox(scope: ParentNode, text: string): HTMLInputElement {
  const l = [...scope.querySelectorAll("label")].find((x) => x.textContent?.startsWith(text));
  if (!l) throw new Error(`no checkbox ${text}`);
  return l.querySelector("input") as HTMLInputElement;
}
const names = (): string[] => [...host.querySelectorAll(".sf-card legend:not(.sf-actions legend)")].map((l) => l.textContent ?? "");

beforeEach(() => {
  list = [obj()];
  vi.clearAllMocks();
});
afterEach(() => {
  root.unmount();
  host.remove();
});

describe("Server filters part", () => {
  it("shows the account, the filter in full, and the generated script, with nothing hidden", async () => {
    await mount();
    expect(host.querySelector("h5")?.textContent).toBe("Main");
    expect((host.querySelector(".sf-status") as HTMLElement).textContent).toContain("On your mail server");
    expect((host.querySelector(".sf-card input[type=text]") as HTMLInputElement).value).toBe("News");
    expect(host.textContent).toContain("What runs on your mail server");
    expect(host.querySelector("pre.sf-script")?.textContent).toContain("stop;");
    expect(host.querySelector("details")).toBeNull();
    expect(host.querySelector("[aria-expanded]")).toBeNull();
    for (const b of host.querySelectorAll("button")) {
      const name = `${b.textContent} ${b.getAttribute("aria-label") ?? ""}`;
      expect(name, "a button named like a disclosure").not.toMatch(/\b(more|show|advanced|expand)/i);
    }
    // Folders are this account's only.
    const sel = byAria("Folder for filter 1") as HTMLSelectElement;
    expect([...sel.options].map((o) => o.textContent)).toEqual(["Choose a folder", "News folder", "Receipts"]);
    expect(sel.value).toBe("M1");
  });

  it("says plainly that filters cannot delete or forward, and explains the semantics", async () => {
    await mount();
    expect(host.textContent).toContain("Filters cannot delete or forward mail");
    expect(host.textContent).toContain("out-of-office reply always runs first");
    expect(host.textContent).toContain("a copy goes into each folder, unless the first one also stops");
    expect(host.textContent).toContain("has no effect on the copy that was moved");
    expect(host.textContent).toContain("also ticks Stop");
    expect(host.textContent).not.toMatch(/reject|redirect/i);
  });

  it("says when a value is wrapped in quote marks, and that matching ignores capitals", async () => {
    await mount();
    expect(host.textContent).toContain("Matching ignores capital letters");
    const value = host.querySelector(".sf-condition input.text-input:last-of-type") as HTMLInputElement;
    expect(host.querySelector(".sf-quote-hint")).toBeNull();
    setValue(value, '"mailroom filter test"');
    const hint = host.querySelector(".sf-quote-hint");
    expect(hint?.textContent).toContain("Quote marks are matched as part of the text");
    expect(value.getAttribute("aria-describedby")).toBe(hint?.id);
    setValue(value, "mailroom filter test");
    expect(host.querySelector(".sf-quote-hint")).toBeNull();
    expect(value.hasAttribute("aria-describedby")).toBe(false);
  });

  it("recognises straight and curly quotes, and not a lone or inner quote", () => {
    expect(isQuoted('"a"')).toBe(true);
    expect(isQuoted("'a'")).toBe(true);
    expect(isQuoted("\u201Ca\u201D")).toBe(true);
    expect(isQuoted("\u2018a\u2019")).toBe(true);
    expect(isQuoted('  "a"  ')).toBe(true);
    expect(isQuoted('"')).toBe(false);
    expect(isQuoted('say "hi" there')).toBe(false);
    expect(isQuoted("it's")).toBe(false);
    expect(isQuoted("")).toBe(false);
  });

  it("shows the header-name field only for Another header", async () => {
    await mount();
    expect(host.querySelector('[aria-label^="Condition 1 of filter 1: header name"]')).toBeNull();
    setSelect(byAria("Condition 1 of filter 1: what to look at") as HTMLSelectElement, "header");
    expect(host.querySelector('[aria-label^="Condition 1 of filter 1: header name"]')).not.toBeNull();
    setSelect(byAria("Condition 1 of filter 1: what to look at") as HTMLSelectElement, "subject");
    expect(host.querySelector('[aria-label^="Condition 1 of filter 1: header name"]')).toBeNull();
  });

  it("adds, reorders and deletes filters; adds and removes conditions", async () => {
    await mount();
    click(button("Add filter"));
    expect(host.querySelectorAll(".sf-filter")).toHaveLength(2);
    expect(host.querySelector(".sf-dirty")?.textContent).toContain("not saved");
    setValue(host.querySelectorAll(".sf-card .sf-head input[type=text]")[1] as HTMLInputElement, "Second");
    expect(names()).toEqual(["Filter 1: News", "Filter 2: Second"]);
    click(byAria("Move filter 2 up"));
    expect(names()).toEqual(["Filter 1: Second", "Filter 2: News"]);
    expect((byAria("Move filter 1 up") as HTMLButtonElement).disabled).toBe(true);
    expect((byAria("Move filter 2 down") as HTMLButtonElement).disabled).toBe(true);
    click(byAria("Add condition to filter 1"));
    expect(host.querySelectorAll(".sf-filter")[0]!.querySelectorAll(".sf-condition")).toHaveLength(2);
    click(byAria("Remove condition 2 of filter 1"));
    expect(host.querySelectorAll(".sf-filter")[0]!.querySelectorAll(".sf-condition")).toHaveLength(1);
    expect((byAria("Remove condition 1 of filter 1") as HTMLButtonElement).disabled).toBe(true);
    click(byAria("Delete filter 1"));
    expect(names()).toEqual(["Filter 1: News"]);
    // Back to what is stored, so there is nothing unsaved to say.
    expect(host.querySelector(".sf-dirty")).toBeNull();
  });

  it("ticks Stop when Move to folder is ticked on a new filter", async () => {
    list = [obj({ filters: [] })];
    await mount();
    click(button("Add filter"));
    const card = host.querySelector(".sf-filter") as HTMLElement;
    expect(checkbox(card, "Stop").checked).toBe(false);
    click(checkbox(card, "Move to folder"));
    expect(checkbox(card, "Stop").checked).toBe(true);
  });

  it("saves the whole ordered list with isEnabled and the folder", async () => {
    await mount();
    click(button("Add filter"));
    const second = host.querySelectorAll(".sf-filter")[1] as HTMLElement;
    setValue(second.querySelector(".sf-head input[type=text]") as HTMLInputElement, "Receipts");
    setValue(byAria("Condition 1 of filter 2: the text") as HTMLInputElement, "receipt");
    setSelect(byAria("Condition 1 of filter 2: what to look at") as HTMLSelectElement, "subject");
    click(checkbox(second, "Move to folder"));
    setSelect(byAria("Folder for filter 2") as HTMLSelectElement, "M2");
    click(checkbox(second, "Mark as read"));
    click(checkbox(second, "On"));
    click(button("Save filters"));
    await flush();
    expect(serverFiltersSet).toHaveBeenCalledTimes(1);
    const [id, filters] = serverFiltersSet.mock.calls[0] as [string, ServerFilter[]];
    expect(id).toBe("A1");
    expect(filters).toEqual([
      filter(),
      {
        id: "", name: "Receipts", isEnabled: false, match: "all",
        conditions: [{ field: "subject", headerName: "", op: "contains", value: "receipt" }],
        actions: [{ type: "move", mailboxId: "M2" }, { type: "markRead" }, { type: "stop" }],
      },
    ].map((f) => {
      const { needsFolder: _n, ...rest } = f as ServerFilter;
      return rest;
    }));
    expect(host.textContent).toContain("Saved, and on your mail server");
  });

  it("stops an unfinished filter before any request", async () => {
    list = [obj({ filters: [] })];
    await mount();
    click(button("Add filter"));
    click(button("Save filters"));
    await flush();
    expect(serverFiltersSet).not.toHaveBeenCalled();
    expect(host.querySelector(".sf-error")?.textContent).toContain("no text");
  });

  it("renders a foreign-script result as a warning with what to do", async () => {
    serverFiltersSet.mockResolvedValueOnce({
      ok: true,
      value: obj({ serverState: "not_on_server", serverDetail: 'The script "webmail" is active on your mail server.' }),
    });
    await mount();
    setValue(host.querySelector(".sf-head input[type=text]") as HTMLInputElement, "News 2");
    click(button("Save filters"));
    await flush();
    const status = host.querySelector(".sf-status") as HTMLElement;
    expect(status.textContent).toContain('"webmail"');
    expect(status.textContent).toContain("turn off the other filters");
    expect(status.classList.contains("warn")).toBe(true);
    expect(host.textContent).toContain("Saved in Mailroom, but not put on your mail server");
  });

  it("renders overQuota and forbidden refusals beside Save, keeping what was typed", async () => {
    await mount();
    setValue(host.querySelector(".sf-head input[type=text]") as HTMLInputElement, "Typed");
    serverFiltersSet.mockResolvedValueOnce({ ok: false, error: "The filters are 70000 bytes; the server accepts at most 65536." });
    click(button("Save filters"));
    await flush();
    expect(host.querySelector(".sf-error")?.textContent).toContain("70000 bytes");
    expect((host.querySelector(".sf-head input[type=text]") as HTMLInputElement).value).toBe("Typed");
    serverFiltersSet.mockResolvedValueOnce({
      ok: false,
      error: "The mail server did not accept the change, so nothing was saved: it lacks the imap4flags extension",
    });
    click(button("Save filters"));
    await flush();
    expect(host.querySelector(".sf-error")?.textContent).toContain("nothing was saved");
    expect(host.querySelector('[role="alert"]')).not.toBeNull();
  });

  it("renders needs a folder, the legacy-script sentence and an unsupported account", async () => {
    list = [
      obj({ legacyScriptKept: true, filters: [filter({ needsFolder: true, actions: [{ type: "move", mailboxId: "GONE" }] })] }),
      obj({ id: "A2", accountName: "Other", isSupported: false, unsupportedReason: "This provider has no ManageSieve service." }),
    ];
    await mount();
    expect(host.textContent).toContain("Needs a folder");
    expect(host.textContent).toContain("old out-of-office script was left on your mail server");
    const second = host.querySelectorAll(".sf-account")[1]!;
    expect(second.textContent).toContain("Other");
    expect(second.textContent).toContain("This provider has no ManageSieve service.");
    expect(second.querySelector("button")).toBeNull();
    // A moved-to folder that is gone is not silently re-pointed.
    expect((byAria("Folder for filter 1") as HTMLSelectElement).value).toBe("");
  });

  it("checks the server and takes only its status", async () => {
    serverFiltersCheck.mockResolvedValueOnce(obj({ serverState: "modified", serverDetail: "The script was edited on the server." }));
    await mount();
    setValue(host.querySelector(".sf-head input[type=text]") as HTMLInputElement, "Edited");
    click(button("Check the server"));
    await flush();
    expect(serverFiltersCheck).toHaveBeenCalledWith("A1");
    expect(serverFiltersSet).not.toHaveBeenCalled();
    expect((host.querySelector(".sf-status") as HTMLElement).textContent).toContain("edited on the server");
    expect((host.querySelector(".sf-head input[type=text]") as HTMLInputElement).value).toBe("Edited");
  });

  it("says when the server has no filters API", async () => {
    list = null;
    await mount();
    expect(host.textContent).toContain("cannot set filters");
  });
});

// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// Bundles under Areas and drawers (ADR-065): mark an area as a bundle or back to
// a list, the per-bundle Notify me setting, and the member list with Remove.
// Everything is on screen at once, and the server's refusal is in plain words.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Area } from "@mailroom/client-core/jmap";

const updateArea = vi.fn();
const setBundleMember = vi.fn();
vi.mock("../../../state", () => ({
  useApp: () => ({ actions: { updateArea, setBundleMember } }),
}));

import { BundlesSection, memberFromInput } from "./BundlesSection";
import { settle } from "../../../../testing/settle";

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
    presentation: "list",
    notify: false,
    members: [],
    ...over,
  };
}

let root: Root;
let host: HTMLElement;
const tick = async (): Promise<void> => {
  await settle();
  await settle();
};
const click = (el: Element | null | undefined): void => {
  if (!el) throw new Error("nothing to click");
  flushSync(() => (el as HTMLElement).click());
};
const mount = (areas: Area[]): void => flushSync(() => root.render(<BundlesSection areas={areas} />));

beforeEach(() => {
  updateArea.mockReset();
  setBundleMember.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("memberFromInput", () => {
  it("reads an address as a sender and anything else as a list", () => {
    expect(memberFromInput(" News@Example.com ")).toEqual({ kind: "address", key: "news@example.com" });
    expect(memberFromInput("<news.example.com>")).toEqual({ kind: "list", key: "<news.example.com>" });
    expect(memberFromInput("   ")).toBeNull();
  });
});

describe("BundlesSection", () => {
  it("marks an area as a bundle", async () => {
    updateArea.mockResolvedValue({ ok: true, refusal: null });
    mount([area()]);
    const radios = host.querySelectorAll<HTMLInputElement>("input[type=radio]");
    expect(radios[0]?.checked).toBe(true);
    click(radios[1]);
    await tick();
    expect(updateArea).toHaveBeenCalledWith("A1", { presentation: "bundle" });
  });

  it("shows the server's refusal to make a bundle with members a list in plain words", async () => {
    updateArea.mockResolvedValue({
      ok: false,
      refusal: "Refused: store: a bundle that holds members cannot become a list; remove its members first",
    });
    mount([area({ presentation: "bundle", members: [{ kind: "address", key: "a@example.com" }] })]);
    click(host.querySelectorAll<HTMLInputElement>("input[type=radio]")[0]);
    await tick();
    expect(updateArea).toHaveBeenCalledWith("A1", { presentation: "list" });
    expect(host.querySelector("[role=alert]")?.textContent).toContain("Remove this bundle's senders and lists first");
  });

  it("shows Notify me only for a bundle, off by default, with its description, and writes it", async () => {
    updateArea.mockResolvedValue({ ok: true, refusal: null });
    mount([area()]);
    expect(host.textContent).not.toContain("Notify me");
    mount([area({ presentation: "bundle" })]);
    const box = host.querySelector<HTMLInputElement>("input[type=checkbox]");
    expect(box?.checked).toBe(false);
    expect(host.textContent).toContain("Off by default");
    expect(box?.closest("label")?.textContent).toBe("Notify me");
    click(box);
    await tick();
    expect(updateArea).toHaveBeenCalledWith("A1", { notify: true });
  });

  it("lists the members and removes one, with every control visible", async () => {
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    mount([
      area({
        presentation: "bundle",
        members: [
          { kind: "address", key: "a@example.com" },
          { kind: "list", key: "news.example.com" },
        ],
      }),
    ]);
    expect(host.textContent).toContain("a@example.com (sender)");
    expect(host.textContent).toContain("news.example.com (list)");
    expect(host.querySelector("details")).toBeNull();
    const remove = [...host.querySelectorAll("button")].filter((b) => b.textContent === "Remove");
    expect(remove).toHaveLength(2);
    expect(remove[0]?.getAttribute("aria-label")).toBeNull();
    click(remove[1]);
    await tick();
    expect(setBundleMember).toHaveBeenCalledWith("A1", { kind: "list", key: "news.example.com" }, false);
  });

  it("adds a typed sender", async () => {
    setBundleMember.mockResolvedValue({ ok: true, refusal: null });
    mount([area({ presentation: "bundle" })]);
    const input = host.querySelector<HTMLInputElement>("input[type=text]");
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
    flushSync(() => {
      setter?.call(input, "New@Example.com");
      input?.dispatchEvent(new Event("input", { bubbles: true }));
    });
    click([...host.querySelectorAll("button")].find((b) => b.textContent === "Add"));
    await tick();
    expect(setBundleMember).toHaveBeenCalledWith("A1", { kind: "address", key: "new@example.com" }, true);
  });
});

describe("when a bundle's mail comes in (ADR-083)", () => {
  const radio = (label: string): HTMLInputElement => {
    const l = [...host.querySelectorAll("label")].find((x) => x.textContent === label);
    return l?.querySelector("input") as HTMLInputElement;
  };
  const save = (): HTMLButtonElement | undefined => [...host.querySelectorAll("button")].find((b) => b.textContent === "Save time");
  const evening = { at: 1080, days: [1, 5], timeZone: "Europe/Berlin" };

  it("is not drawn for a list, nor against a server without it", () => {
    mount([area({ schedule: null })]);
    expect(host.textContent).not.toContain("As it arrives");
    mount([area({ presentation: "bundle" })]);
    expect(host.textContent).not.toContain("As it arrives");
  });

  it("saves a set time with its button, and not before", async () => {
    updateArea.mockResolvedValue({ ok: true, refusal: null });
    mount([area({ presentation: "bundle", schedule: null })]);
    expect(radio("As it arrives").checked).toBe(true);
    click(radio("At a set time"));
    expect(updateArea).not.toHaveBeenCalled();
    click(radio("Sunday"));
    click(save());
    await tick();
    expect(updateArea).toHaveBeenCalledWith("A1", {
      schedule: { at: 1080, days: [1, 2, 3, 4, 5, 6], timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone },
    });
  });

  it("shows the saved time and turns it off at once", async () => {
    updateArea.mockResolvedValue({ ok: true, refusal: null });
    mount([area({ presentation: "bundle", schedule: evening })]);
    expect(host.querySelector<HTMLInputElement>("input[type=time]")?.value).toBe("18:00");
    expect(radio("Friday").checked).toBe(true);
    expect(radio("Tuesday").checked).toBe(false);
    expect(save()?.disabled).toBe(true);
    click(radio("As it arrives"));
    await tick();
    expect(updateArea).toHaveBeenCalledWith("A1", { schedule: null });
  });

  it("can't be saved without a day, and says why", () => {
    mount([area({ presentation: "bundle", schedule: { ...evening, days: [1] } })]);
    click(radio("Monday"));
    expect(save()?.disabled).toBe(true);
    expect(host.querySelector("[role=alert]")?.textContent).toBe("Choose at least one day.");
  });
});

// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { Contact } from "@mailroom/client-core/jmap";
import type { ContactsApi } from "./api";
import { settle } from "../../../testing/settle";

vi.mock("../../state", () => ({ useApp: () => ({ client: { blobUrl: (id: string, name: string, type: string) => `/d/${id}/${name}?type=${type}` } }) }));
const jpeg = vi.hoisted(() => ({ of: null as Blob | null }));
vi.mock("./picture", async (orig) => ({ ...(await orig<object>()), asJpeg: async () => jpeg.of }));

import { PhotoOfContact, PhotoOrLetter } from "./Photo";
import { fitted } from "./picture";

const card = { id: "k", addressBookId: "b", isReadOnly: false, isDeleting: false };
const ann = (more: Partial<Contact>): Contact => ({ id: "c", displayName: "Ann", name: "Ann", addresses: [], photo: null, ...more }) as Contact;
const theirs = { blobId: "photo-1", source: "addressBook" };

let host: HTMLElement;
let root: Root;
let calls: unknown[][];
let answer: { ok: true; value: undefined } | { ok: false; error: "photoRefused" };
let said: string[];
const api = {
  update: async (...a: unknown[]) => (calls.push(["update", ...a]), answer),
  setPhoto: async (...a: unknown[]) => (calls.push(["setPhoto", ...a]), answer),
} as unknown as ContactsApi;

function show(c: Contact): void {
  flushSync(() => root.render(<PhotoOfContact api={api} contact={c} onMessage={(m) => said.push(m)} onChanged={() => calls.push(["changed"])} />));
}
const buttons = (): string[] => [...document.querySelectorAll("button")].map((b) => b.textContent ?? "");
async function click(name: string, last = false): Promise<void> {
  const all = [...document.querySelectorAll("button")].filter((b) => b.textContent === name);
  flushSync(() => all[last ? all.length - 1 : 0]?.click());
  await settle();
}
async function choose(): Promise<void> {
  const input = host.querySelector<HTMLInputElement>('input[type="file"]')!;
  Object.defineProperty(input, "files", { configurable: true, value: [new File(["x"], "a.heic")] });
  flushSync(() => input.dispatchEvent(new Event("change", { bubbles: true })));
  await settle();
}

describe("the photo on a contact's page", () => {
  beforeEach(() => {
    host = document.createElement("div");
    document.body.replaceChildren(host);
    root = createRoot(host);
    calls = [];
    said = [];
    answer = { ok: true, value: undefined };
    jpeg.of = new Blob(["j"]);
  });
  afterEach(() => flushSync(() => root.unmount()));

  it("is not there for a server without photos", () => {
    const { photo: _none, ...old } = ann({});
    show(old as Contact);
    expect(host.textContent).toBe("");
  });

  it("offers to add one, and sends what the browser made of the file", async () => {
    show(ann({}));
    expect(buttons()).toEqual(["Add photo"]);
    expect(host.querySelector("img")).toBeNull();
    await choose();
    expect(calls).toEqual([["setPhoto", "c", jpeg.of], ["changed"]]);
    expect(said).toEqual(["Photo saved"]);
  });

  it("says so when the browser can't open the file, or the server refuses it", async () => {
    show(ann({}));
    jpeg.of = null;
    await choose();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("can't open this file");
    expect(calls).toEqual([]);
    jpeg.of = new Blob(["j"]);
    answer = { ok: false, error: "photoRefused" };
    await choose();
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("can't use this picture");
    expect(said).toEqual([]);
  });

  it("removes one of ours at once", async () => {
    show(ann({ photo: { blobId: "photo-2", source: "mailroom" } }));
    expect(host.querySelector("img")?.getAttribute("src")).toBe("/d/photo-2/photo.jpg?type=image/jpeg");
    expect(host.querySelector("img")?.getAttribute("alt")).toBe("");
    await click("Remove photo");
    expect(calls).toEqual([["update", "c", { photo: null }], ["changed"]]);
  });

  it("asks first when it goes from the address book too, and says where it comes from", async () => {
    show(ann({ photo: theirs, cards: [card] }));
    expect(host.textContent).toContain("comes from your address book");
    expect(host.textContent).toContain("replaces the one in your address book");
    await click("Remove photo");
    expect(calls).toEqual([]);
    expect(document.body.textContent).toContain("removed from your address book too");
    await click("Remove photo", true);
    expect(calls).toEqual([["update", "c", { photo: null }], ["changed"]]);
  });

  it("promises nothing for a card that can't be changed", () => {
    show(ann({ photo: theirs, cards: [{ ...card, isReadOnly: true }] }));
    expect(host.textContent).not.toContain("replaces the one");
  });

  it("says that a web address is not opened", () => {
    show(ann({ photoIsLink: true }));
    expect(host.textContent).toContain("doesn't open it");
    expect(host.querySelector("img")).toBeNull();
  });

  it("takes a photo that doesn't load away", () => {
    show(ann({ photo: theirs }));
    flushSync(() => host.querySelector("img")?.dispatchEvent(new Event("error")));
    expect(host.querySelector("img")).toBeNull();
    show(ann({ photo: { ...theirs, blobId: "photo-3" } }));
    expect(host.querySelector("img")).not.toBeNull();
  });
});

describe("in the contacts list", () => {
  it("is the photo, or the first letter of the name", () => {
    const h = document.createElement("div");
    const r = createRoot(h);
    const of = (c: Contact): string => {
      flushSync(() => r.render(<PhotoOrLetter contact={c} />));
      return h.querySelector("img") ? "photo" : (h.textContent ?? "");
    };
    expect(of(ann({ photo: theirs }))).toBe("photo");
    expect(of(ann({ name: "“élan" }))).toBe("É");
    expect(of(ann({ name: "", displayName: "" }))).toBe("");
    flushSync(() => r.unmount());
  });
});

it("a picture is made to fit and never larger", () => {
  expect(fitted(4000, 3000)).toEqual({ width: 1024, height: 768 });
  expect(fitted(100, 50)).toEqual({ width: 100, height: 50 });
  expect(fitted(9000, 1)).toEqual({ width: 1024, height: 1 });
});

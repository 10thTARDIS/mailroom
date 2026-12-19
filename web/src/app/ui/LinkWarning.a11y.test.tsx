// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE LINK WARNING PAGE UNDER AXE (ADR-063, #319), in each state it has: a link
// with a reason, an international name (decoded and wire forms), a link that is
// not there, and a read that failed. jsdom has no layout, so contrast and target
// size are measured only by the browser lane. THE CONTROL: the same page with an
// unnamed button must be reported, or a green result could mean "axe saw nothing".

import axe from "axe-core";
import { afterEach, describe, expect, it } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { LinkEntry } from "@mailroom/client-core/jmap";
import { LinkWarning } from "./LinkWarning";

let host: HTMLDivElement | null = null;
let root: Root | null = null;

afterEach(() => {
  if (root) flushSync(() => root!.unmount());
  host?.remove();
  host = root = null;
});

const ENTRY: LinkEntry = {
  partId: "1",
  type: "text/html",
  index: 0,
  href: "https://bank.example@evil.example.net/login",
  host: "evil.example.net",
  domain: "example.net",
  findings: [
    { signal: "userinfo", strength: "warn" },
    { signal: "insecure", strength: "annotate" },
  ],
};
const IDN: LinkEntry = {
  ...ENTRY,
  href: "https://xn--bcher-kva.example/",
  host: "bücher.example",
  domain: "xn--bcher-kva.example",
  findings: [{ signal: "punycode", strength: "annotate" }, { signal: "somethingNew", strength: "annotate" }],
};

function mount(entry: LinkEntry | null, state: "found" | "missing" | "error"): void {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  flushSync(() => root!.render(<LinkWarning entry={entry} state={state} onBack={() => {}} />));
}

async function violations(): Promise<string[]> {
  const result = await axe.run(host!, {
    rules: { "color-contrast": { enabled: false }, "target-size": { enabled: false }, region: { enabled: false } },
  });
  return result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html).join(" | ")}`);
}

const STATES: Array<[string, () => void]> = [
  ["a link with reasons", () => mount(ENTRY, "found")],
  ["an international name, with an unknown signal", () => mount(IDN, "found")],
  ["a link that is not there", () => mount(null, "missing")],
  ["a read that failed", () => mount(null, "error")],
];

describe("the link warning page has no axe violations", () => {
  for (const [name, arrange] of STATES) {
    it(name, async () => {
      arrange();
      expect(await violations()).toEqual([]);
      const ran = await axe.run(host!, { runOnly: ["button-name", "link-name", "page-has-heading-one", "heading-order"] });
      expect(ran.passes.map((p) => p.id)).toContain("button-name");
    });
  }

  it("names every control by its visible text, and has one h1 and a main landmark", () => {
    mount(ENTRY, "found");
    expect(host!.querySelectorAll("h1")).toHaveLength(1);
    expect(host!.querySelector("main")).not.toBeNull();
    const names = Array.from(host!.querySelectorAll("button, a")).map((e) => e.textContent);
    expect(names).toEqual(["Back to the message", "Open example.net anyway", "Copy the address"]);
    for (const el of Array.from(host!.querySelectorAll("button, a"))) {
      expect(el.getAttribute("aria-label")).toBeNull();
    }
  });

  it("CONTROL: an unnamed button is reported", async () => {
    mount(ENTRY, "found");
    const b = document.createElement("button");
    host!.appendChild(b);
    expect((await violations()).join("\n")).toMatch(/button-name/);
  });
});

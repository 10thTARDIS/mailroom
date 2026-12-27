// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// THE S/MIME LINE (#431), rendered for real: one sentence per form, nothing for
// an ordinary message, the signature listed as the signature, and a negative
// control that fails if a signed S/MIME message is ever presented as verified.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { EmailBodyPart, SmimeInfo } from "@mailroom/client-core/jmap";

vi.mock("../../state", () => ({
  useApp: () => ({
    client: { blobUrl: (id: string, name: string) => `/blob/${id}/${name}` },
    actions: {},
  }),
}));

import { SmimeLine } from "./SmimeLine";
import { listedParts } from "../messageParts";

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

const part = (partId: string, name: string, type: string): EmailBodyPart =>
  ({ partId, blobId: `B${partId}`, name, type, size: 10, riskyType: null }) as unknown as EmailBodyPart;
const P7S = part("2", "smime.p7s", "application/pkcs7-signature");
const P7M = part("1", "smime.p7m", "application/pkcs7-mime");

function render(smime: SmimeInfo | null | undefined, attachments: EmailBodyPart[] = []): void {
  flushSync(() => root.render(<SmimeLine email={{ smime, attachments }} />));
}
const text = () => host.textContent ?? "";

describe("each S/MIME form says what it is", () => {
  it("signed", () => {
    render({ form: "signed", signaturePartId: "2" }, [P7S]);
    expect(text()).toContain("Signed with S/MIME. Mailroom doesn't check S/MIME signatures.");
    expect(host.querySelector('[role="status"]')).not.toBeNull();
  });
  it("encrypted", () => {
    render({ form: "encrypted" }, [P7M]);
    expect(text()).toContain(
      "Encrypted with S/MIME. Mailroom can't open it. Open it in a mail app that has your S/MIME certificate.",
    );
  });
  it("opaque signed", () => {
    render({ form: "opaqueSigned" }, [P7M]);
    expect(text()).toContain("Signed with S/MIME in a form Mailroom can't open.");
  });
  it("an ordinary message shows nothing", () => {
    render(null);
    expect(host.childElementCount).toBe(0);
    render(undefined);
    expect(host.childElementCount).toBe(0);
  });
});

describe("the signature is listed as the signature", () => {
  it("shows smime.p7s as a download beside the notice, and not among the attachments", () => {
    render({ form: "signed", signaturePartId: "2" }, [P7S]);
    const link = host.querySelector<HTMLAnchorElement>("a");
    expect(link?.textContent).toBe("smime.p7s");
    expect(link?.getAttribute("href")).toBe("/blob/B2/smime.p7s");
    const listed = listedParts({ attachments: [P7S, part("3", "report.pdf", "application/pdf")], smime: { form: "signed", signaturePartId: "2" } });
    expect(listed.map((p) => p.name)).toEqual(["report.pdf"]);
  });
  it("keeps smime.p7m downloadable in the attachment list for the other forms", () => {
    for (const form of ["encrypted", "opaqueSigned"] as const) {
      expect(listedParts({ attachments: [P7M], smime: { form } }).map((p) => p.name)).toEqual(["smime.p7m"]);
    }
    render({ form: "encrypted" }, [P7M]);
    expect(host.querySelector("a")).toBeNull();
  });
});

// NEGATIVE CONTROL: a signed S/MIME message is never presented as verified. Even
// when the server sends fields claiming otherwise, the reader shows no check mark,
// no signer, no "verified" and none of the verified/trust classes.
describe("never shown as verified", () => {
  const claimsVerified = (el: HTMLElement): boolean =>
    /verified|checks out|trusted|signed by|✓|✔|☑/i.test(el.textContent ?? "") ||
    el.querySelector('[class*="verified"],[class*="trusted"],[class*="success"]') !== null;

  it("the check can see a verified claim (control)", () => {
    const probe = document.createElement("div");
    const p = document.createElement("p");
    p.className = "signature-line-verified";
    p.textContent = "Signed, and the signature checks out.";
    probe.appendChild(p);
    expect(claimsVerified(probe)).toBe(true);
  });

  it("a hostile server value changes nothing", () => {
    const hostile = {
      form: "signed",
      signaturePartId: "2",
      verified: true,
      signer: "Alice <alice@example.com>",
      state: "verified",
    } as unknown as SmimeInfo;
    render(hostile, [P7S]);
    expect(host.childElementCount).toBeGreaterThan(0);
    expect(claimsVerified(host)).toBe(false);
    expect(text()).not.toContain("Alice");
    for (const form of ["signed", "encrypted", "opaqueSigned"] as const) {
      render({ form }, [P7S, P7M]);
      expect(claimsVerified(host)).toBe(false);
    }
  });
});

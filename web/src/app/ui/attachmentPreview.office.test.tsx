// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// The Office/ODF text preview, rendered for real (ADR-058).
//
// Two claims. (1) The text is the SERVER's output and is shown as text nodes, so a
// document whose text is markup creates no element and runs nothing. (2) The
// attachment's own bytes never reach this tab: the only call is the JMAP method,
// and a refusal is shown as its plain-English reason.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import type { BlobPreviewText } from "@mailroom/client-core/jmap";
import type { EmailBodyPart } from "@mailroom/client-core/jmap";

const DOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document";

const client = {
  blobPreviewText: vi.fn<(id: string) => Promise<BlobPreviewText>>(),
  fetchPart: vi.fn(),
  previewUrl: vi.fn(),
  probeBlob: vi.fn(),
  blobUrl: vi.fn(),
};
vi.mock("../state", () => ({ useApp: () => ({ client }) }));

import { PreviewBody } from "./attachmentPreview";
import { PREVIEW_TEXT_MAX_CHARS } from "./attachmentPreviewPolicy";

let host: HTMLDivElement;
let root: Root;
const settle = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));

function part(over: Partial<EmailBodyPart> = {}): EmailBodyPart {
  return {
    partId: "2",
    blobId: "B1.2",
    size: 2048,
    name: "report.docx",
    type: DOCX,
    charset: null,
    disposition: "attachment",
    cid: null,
    ...over,
  };
}

async function show(p: EmailBodyPart): Promise<void> {
  flushSync(() => root.render(<PreviewBody part={p} />));
  await settle();
  await settle();
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  vi.clearAllMocks();
  delete (window as unknown as Record<string, unknown>).__pwned;
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("an Office or ODF preview", () => {
  it("shows the extracted text as one text node, with the text-only note", async () => {
    const hostile = "<script>window.__pwned = 1</script><img src=x onerror=\"window.__pwned = 2\">\nsecond line";
    client.blobPreviewText.mockResolvedValue({
      available: true,
      format: "docx",
      text: hostile,
      characters: hostile.length,
    });
    await show(part());
    const pre = host.querySelector("pre.viewer-text") as HTMLPreElement;
    expect(pre.textContent).toBe(hostile);
    expect(pre.children.length).toBe(0);
    for (const tag of ["script", "img", "iframe", "svg", "a"]) {
      expect(host.querySelectorAll(tag).length, `<${tag}>`).toBe(0);
    }
    expect((window as unknown as Record<string, unknown>).__pwned).toBeUndefined();
    expect(host.textContent).toContain("Text only: formatting, images and embedded objects are not shown.");
    // The attachment's bytes were never fetched, framed or probed.
    expect(client.blobPreviewText).toHaveBeenCalledWith("B1.2");
    expect(client.fetchPart).not.toHaveBeenCalled();
    expect(client.previewUrl).not.toHaveBeenCalled();
    expect(client.probeBlob).not.toHaveBeenCalled();
  });

  it("flags a very long text as shortened instead of silently cutting it", async () => {
    const text = "a".repeat(PREVIEW_TEXT_MAX_CHARS + 5);
    client.blobPreviewText.mockResolvedValue({ available: true, format: "docx", text, characters: text.length });
    await show(part());
    expect((host.querySelector("pre.viewer-text") as HTMLElement).textContent?.length).toBe(PREVIEW_TEXT_MAX_CHARS);
    expect(host.textContent).toContain("Preview shortened");
  });

  it.each([
    ["macroEnabled", "Can't preview: this document contains macros."],
    ["encrypted", "Can't preview: this document is password-protected."],
    ["legacyFormat", "Can't preview: this is an older binary Office format. Download it to open it."],
    ["quarantined", "Can't preview: this attachment is held. Release it first to preview it."],
    ["busy", "Can't preview: Mailroom is busy previewing other documents; try again in a moment."],
  ])("explains a %s refusal in plain English and shows no text", async (reason, sentence) => {
    client.blobPreviewText.mockResolvedValue({
      available: false,
      refusal: { reason, message: "server wording" },
    });
    await show(part());
    expect(host.textContent).toContain(sentence);
    expect(host.querySelector("pre")).toBeNull();
  });

  it("falls back to the server's sentence for a reason it does not know", async () => {
    client.blobPreviewText.mockResolvedValue({
      available: false,
      refusal: { reason: "somethingNew", message: "Can't preview: something new." },
    });
    await show(part());
    expect(host.textContent).toContain("Can't preview: something new.");
  });

  it("falls back to no-preview when the call itself fails", async () => {
    client.blobPreviewText.mockRejectedValue(new Error("network"));
    await show(part());
    expect(host.textContent).toContain("No preview for this file type");
  });

  it("offers an Office file declared as octet-stream by its extension, and asks the server", async () => {
    client.blobPreviewText.mockResolvedValue({ available: true, format: "docx", text: "hi", characters: 2 });
    await show(part({ type: "application/octet-stream" }));
    expect(client.blobPreviewText).toHaveBeenCalledTimes(1);
    expect(host.querySelector("pre.viewer-text")?.textContent).toBe("hi");
  });
});

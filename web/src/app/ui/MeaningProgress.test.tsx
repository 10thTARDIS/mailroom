// SPDX-License-Identifier: AGPL-3.0-only

import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { MeaningProgress } from "./AccountHealthPanel";

describe("MeaningProgress (ADR-067)", () => {
  const html = (h: Parameters<typeof MeaningProgress>[0]["health"]): string => renderToStaticMarkup(<MeaningProgress health={h} />);

  it("says how far it is, never more than all", () => {
    expect(html({ ready: false, prepared: 40, messages: 100 })).toContain("40 of 100 messages so far");
    expect(html({ ready: false, prepared: 105, messages: 100 })).toContain("100 of 100");
    expect(html({ ready: false, prepared: 0, messages: 0 })).toContain("is being prepared<");
  });

  it("is quiet when it is ready or off", () => {
    expect(html({ ready: true, prepared: 5, messages: 5 })).toBe("");
    expect(html(undefined)).toBe("");
  });
});

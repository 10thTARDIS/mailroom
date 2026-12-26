// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

import { ROW_PHOTOS_FRESH_MS, connectRowPhotos, refreshRowPhotos, setRowPhotos, useRowPhoto } from "./rowPhotos";
import { applyRowPhotos, loadRowPhotos } from "./prefs";
import { settle } from "../testing/settle";

let host: HTMLElement;
let root: Root;
function Probe(): React.JSX.Element {
  return <p>{useRowPhoto(" Ann@Example.com ") ?? "none"}</p>;
}
const shown = async (): Promise<string> => {
  await settle();
  return host.textContent ?? "";
};

describe("photos in the message list", () => {
  beforeEach(() => {
    localStorage.clear();
    host = document.createElement("div");
    root = createRoot(host);
    flushSync(() => root.render(<Probe />));
  });
  afterEach(() => {
    flushSync(() => root.unmount());
    setRowPhotos(false);
    connectRowPhotos(null);
    vi.useRealTimers();
  });

  it("asks nothing until it is turned on, and forgets when it is turned off", async () => {
    const ask = vi.fn(async () => new Map([["ann@example.com", "photo-1"]]));
    connectRowPhotos(ask);
    refreshRowPhotos(true);
    expect(await shown()).toBe("none");
    expect(ask).not.toHaveBeenCalled();
    expect(loadRowPhotos()).toBe(false);

    applyRowPhotos(true);
    expect(await shown()).toBe("photo-1");
    expect(loadRowPhotos()).toBe(true);
    applyRowPhotos(false);
    expect(await shown()).toBe("none");
  });

  it("asks again only after a while, or after a change", async () => {
    const ask = vi.fn(async () => new Map([["ann@example.com", "photo-1"]]));
    connectRowPhotos(ask);
    setRowPhotos(true);
    await shown();
    refreshRowPhotos();
    expect(ask).toHaveBeenCalledTimes(1);
    refreshRowPhotos(true);
    expect(ask).toHaveBeenCalledTimes(2);
    const later = Date.now() + ROW_PHOTOS_FRESH_MS + 1;
    vi.spyOn(Date, "now").mockReturnValue(later);
    refreshRowPhotos();
    expect(ask).toHaveBeenCalledTimes(3);
    vi.restoreAllMocks();
  });

  it("keeps what is shown when a read fails, and drops an answer that comes after it was turned off", async () => {
    let fail = false;
    let late: (m: Map<string, string>) => void = () => undefined;
    connectRowPhotos(async () => {
      if (fail) throw new Error("offline");
      return new Map([["ann@example.com", "photo-1"]]);
    });
    setRowPhotos(true);
    expect(await shown()).toBe("photo-1");
    fail = true;
    refreshRowPhotos(true);
    expect(await shown()).toBe("photo-1");

    connectRowPhotos(() => new Promise((done) => (late = done)));
    setRowPhotos(false);
    late(new Map([["ann@example.com", "photo-2"]]));
    expect(await shown()).toBe("none");
  });
});

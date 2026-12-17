// SPDX-License-Identifier: AGPL-3.0-only

import { afterEach, describe, expect, it, vi } from "vitest";

import { downloadArmoredKey } from "./downloadArmoredKey";

describe("the backup download", () => {
  afterEach(() => vi.restoreAllMocks());

  it("goes through a Blob URL that is revoked straight after the click", () => {
    const create = vi.fn(() => "blob:key");
    const revoke = vi.fn();
    vi.stubGlobal("URL", { createObjectURL: create, revokeObjectURL: revoke });
    const clicked: { href: string; download: string }[] = [];
    const anchor = {
      href: "",
      download: "",
      rel: "",
      style: { display: "" },
      click() {
        clicked.push({ href: this.href, download: this.download });
        // Not yet revoked at the moment of the click.
        expect(revoke).not.toHaveBeenCalled();
      },
      remove: vi.fn(),
    };
    const doc = { createElement: () => anchor, body: { appendChild: vi.fn() } } as unknown as Document;
    downloadArmoredKey("-----BEGIN PGP PRIVATE KEY BLOCK-----", "mailroom-key-1a905815.asc", doc);
    expect(clicked).toEqual([{ href: "blob:key", download: "mailroom-key-1a905815.asc" }]);
    expect(revoke).toHaveBeenCalledWith("blob:key");
    expect(anchor.remove).toHaveBeenCalled();
    vi.unstubAllGlobals();
  });
});

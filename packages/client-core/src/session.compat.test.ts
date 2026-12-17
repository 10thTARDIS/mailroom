// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";

import { serverCompatibility } from "./session";

const caps = (c: Record<string, unknown>) => ({ capabilities: c }) as never;

describe("serverCompatibility (ADR-060 section 3.5)", () => {
  it("is ok when every need is met, at the revision asked for", () => {
    const s = caps({ "urn:mailroom:desk": { revision: 3 }, "urn:mailroom:labels": {} });
    expect(serverCompatibility(s, [{ urns: ["urn:mailroom:desk"], revision: 2 }, { urns: ["urn:mailroom:labels"] }]).ok).toBe(true);
  });

  it("accepts a known successor in place of the original", () => {
    const s = caps({ "urn:mailroom:desk:v2": { revision: 1 } });
    expect(serverCompatibility(s, [{ urns: ["urn:mailroom:desk", "urn:mailroom:desk:v2"] }]).ok).toBe(true);
  });

  it("says too new when the server moved to a successor the app does not know", () => {
    const s = caps({ "urn:mailroom:desk:v3": { revision: 1 } });
    const r = serverCompatibility(s, [{ urns: ["urn:mailroom:desk", "urn:mailroom:desk:v2"] }]);
    expect(r.ok).toBe(false);
    expect(r.tooNew).toHaveLength(1);
    expect(r.tooOld).toHaveLength(0);
  });

  it("says too old when the capability is missing, or below the revision", () => {
    expect(serverCompatibility(caps({}), [{ urns: ["urn:mailroom:desk"] }]).tooOld).toHaveLength(1);
    const low = serverCompatibility(caps({ "urn:mailroom:desk": { revision: 1 } }), [{ urns: ["urn:mailroom:desk"], revision: 2 }]);
    expect(low.tooOld).toHaveLength(1);
  });

  it("reads a capability with no revision as revision 1", () => {
    const s = caps({ "urn:mailroom:desk": {} });
    expect(serverCompatibility(s, [{ urns: ["urn:mailroom:desk"], revision: 1 }]).ok).toBe(true);
    expect(serverCompatibility(s, [{ urns: ["urn:mailroom:desk"], revision: 2 }]).ok).toBe(false);
  });
});

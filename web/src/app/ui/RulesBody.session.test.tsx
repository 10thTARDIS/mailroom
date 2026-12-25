// SPDX-License-Identifier: AGPL-3.0-only

// THE RULES LIST WAITS FOR THE SESSION. Opened cold (a reload on `#/settings/rules`) the
// editor mounted before the JMAP client had a session, `listRules` threw "not connected",
// and the page printed "Could not load your rules: the server is unreachable" about a
// server nobody had asked. The same guard the Settings route has: no account id, no
// request; the request is made once the id arrives.

// @vitest-environment jsdom
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const listRules = vi.fn(async () => [] as never[]);
let accountId: string | null = null;
// One object for every render, as the app's own context gives: a new `actions` each time would
// make the page ask again after every answer.
const app = { actions: { listRules }, pushToast: vi.fn() };
vi.mock("../state", () => ({
  useApp: () => app,
  useMailState: () => ({ accountId, labels: {}, mailboxes: {}, areas: {}, rules: [] }),
}));

import { RulesBody } from "./RuleEditor";
import { settle } from "../../testing/settle";

let root: Root;
let host: HTMLElement;
beforeEach(() => {
  listRules.mockClear();
  accountId = null;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

describe("RulesBody and the session", () => {
  it("asks for no rules until the account id has arrived, then asks once", async () => {
    flushSync(() => root.render(<RulesBody />));
    await settle();
    expect(listRules).not.toHaveBeenCalled();
    expect(host.textContent).not.toContain("Could not load your rules");
    accountId = "A1";
    flushSync(() => root.render(<RulesBody />));
    await settle();
    expect(listRules).toHaveBeenCalledTimes(1);
  });
});

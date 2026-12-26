// SPDX-License-Identifier: AGPL-3.0-only

// Finding a server (ADR-078). A small internet of hosts answers here, and every request
// is recorded, so "nothing was asked of it" is something these tests can see.

import { beforeEach, describe, expect, it } from "vitest";

import { findServer, ServerNotFound } from "./findServer";
import type { HttpTransport } from "./host";
// What a real server answers, held to the server's code by
// internal/oauthserver/discovery_test.go.
import METADATA from "./serverMetadata.testdata.json";

const JMAP = "/.well-known/jmap";
const OAUTH = "/.well-known/oauth-authorization-server";

let web: Record<string, () => Response>;
let asked: string[];
const transport: HttpTransport = {
  async fetch(url, init) {
    asked.push(url);
    expect(init?.credentials).toBe("omit");
    expect(init?.headers).toEqual({ Accept: "application/json" });
    const answer = web[url];
    if (!answer) throw new TypeError("Network request failed");
    const res = answer();
    if (init?.redirect === "error" && res.status >= 300 && res.status < 400) throw new TypeError("redirect refused");
    return res;
  },
};

const redirect = (location?: string) => () => new Response(null, { status: 302, headers: location === undefined ? {} : { Location: location } });
const json = (doc: unknown) => () => new Response(JSON.stringify(doc));
const status = (n: number) => () => new Response("", { status: n });

/** The recorded metadata, as the server at `origin` would serve it. */
function metadata(origin: string, change: Record<string, unknown> = {}): Record<string, unknown> {
  const doc = JSON.parse(JSON.stringify(METADATA).replaceAll(METADATA.issuer, origin)) as Record<string, unknown>;
  return { ...doc, ...change };
}
const mailroom = (origin: string) => {
  web[origin + OAUTH] = json(metadata(origin));
};

async function refusal(typed: string): Promise<string> {
  try {
    await findServer(typed, transport);
  } catch (err) {
    if (err instanceof ServerNotFound) return err.reason;
    throw err;
  }
  return "found";
}

beforeEach(() => {
  web = {};
  asked = [];
  mailroom("https://mail.example.com");
});

describe("a server's address", () => {
  it.each(["mail.example.com", " Mail.Example.com ", "https://mail.example.com", "https://mail.example.com/#/inbox?m=1", "mail.example.com/", "mail.example.com:443"])(
    "%j",
    async (typed) => {
      expect(await findServer(typed, transport)).toEqual({
        origin: "https://mail.example.com",
        host: "mail.example.com",
        hostAsWritten: null,
        mailDomain: null,
        outsideMailDomain: false,
        authorizationEndpoint: "https://mail.example.com/oauth/authorize",
      });
      expect(asked).toEqual(["https://mail.example.com" + OAUTH]);
    },
  );

  it("keeps another port, and an address in brackets", async () => {
    mailroom("https://mail.example.com:8443");
    mailroom("https://[2001:db8::1]");
    expect((await findServer("mail.example.com:8443", transport)).host).toBe("mail.example.com:8443");
    expect((await findServer("[2001:DB8::1]", transport)).origin).toBe("https://[2001:db8::1]");
  });

  it("leaves out what follows the host, however long it is", async () => {
    // The pattern this replaced took seconds on such a text.
    const t0 = performance.now();
    await expect(findServer("#".repeat(200_000) + "\n#", transport)).rejects.toMatchObject({ reason: "notAnAddress" });
    expect(performance.now() - t0).toBeLessThan(500);
    for (const rest of ["/", "/a?b#c", "?a/b", "#a"]) {
      await expect(findServer("mail.example.com" + rest, transport)).resolves.toMatchObject({ origin: "https://mail.example.com" });
    }
  });

  it("shows a host with other letters in both its forms", async () => {
    mailroom("https://xn--pst-sna.example:8443");
    expect(await findServer("pöst.example:8443", transport)).toMatchObject({
      host: "xn--pst-sna.example:8443",
      hostAsWritten: "pöst.example:8443",
    });
  });

  it.each(["", "  ", "mail example.com", "https://", "https://user@mail.example.com", "https://mail.example.com\\@evil.example", "mail.example.com:0", "mail.example.com:99999", "mail_1.example.com"])(
    "asks nobody for %j",
    async (typed) => {
      expect(await refusal(typed)).toBe("notAnAddress");
      expect(asked).toEqual([]);
    },
  );

  it.each(["http://mail.example.com", "HTTP://mail.example.com", "ftp://mail.example.com"])("refuses %s without asking", async (typed) => {
    expect(await refusal(typed)).toBe("insecure");
    expect(asked).toEqual([]);
  });
});

describe("an email address", () => {
  it("asks its domain, and never says who it is for", async () => {
    web["https://example.com" + JMAP] = redirect("https://mail.example.com/.well-known/jmap");
    expect(await findServer("ann.secret@Example.com", transport)).toMatchObject({
      origin: "https://mail.example.com",
      mailDomain: "example.com",
      outsideMailDomain: false,
    });
    expect(asked).toEqual(["https://example.com" + JMAP, "https://mail.example.com" + OAUTH]);
    expect(asked.join()).not.toContain("secret");
  });

  it("says when the server is outside the domain", async () => {
    // The end of the name is the same, and the domain is not.
    mailroom("https://mail.example.test");
    web["https://ample.test" + JMAP] = redirect("//mail.example.test/x");
    expect((await findServer("ann@ample.test", transport)).outsideMailDomain).toBe(true);
  });

  it.each([
    ["answers that a sign-in is needed", status(401)],
    ["answers with a session", json({})],
    ["points elsewhere on itself", redirect("/jmap/session")],
  ])("takes the domain itself when it %s", async (_what, answer) => {
    mailroom("https://example.com");
    web["https://example.com" + JMAP] = answer;
    expect(await findServer("ann@example.com", transport)).toMatchObject({ origin: "https://example.com", outsideMailDomain: false });
  });

  it.each([
    ["has no such page", status(404), "noServer"],
    ["redirects to its website", redirect("https://www.example.com/"), "noServer"],
    ["redirects to nowhere", redirect(), "noServer"],
    ["answers everything with its home page", () => new Response("<html>"), "noServer"],
    ["points to plain http", redirect("http://mail.example.com/"), "insecure"],
    ["points to an address with a user name", redirect("https://mail.example.com@evil.example/"), "noServer"],
    ["points to an address with backslashes", redirect("\\\\evil.example/"), "noServer"],
    ["points to a script", redirect("javascript:alert(1)"), "noServer"],
    ["is out of order", status(503), "unreachable"],
  ])("when the domain %s", async (_what, answer, want) => {
    web["https://example.com" + JMAP] = answer;
    web["https://www.example.com" + OAUTH] = status(404);
    web["https://example.com" + OAUTH] = () => new Response("<html>");
    expect(await refusal("ann@example.com")).toBe(want);
  });

  it("guesses no names when the domain does not answer", async () => {
    expect(await refusal("ann@example.com")).toBe("unreachable");
    expect(asked).toEqual(["https://example.com" + JMAP]);
  });

  it.each(["ann@", "ann@localhost", "ann@example.com/x", "ann smith@example.com"])("asks nobody for %j", async (typed) => {
    expect(await refusal(typed)).toBe("notAnAddress");
    expect(asked).toEqual([]);
  });

  it("says so to the app's author when the transport hides redirects", async () => {
    web["https://example.com" + JMAP] = () => ({ type: "opaqueredirect", status: 0, ok: false, url: "", headers: new Headers() }) as unknown as Response;
    await expect(findServer("ann@example.com", transport)).rejects.toThrow("shows where a redirect leads");
  });
});

describe("what the server says about itself", () => {
  const at = "https://mail.example.com";
  it.each([
    ["another issuer", { issuer: "https://evil.example" }, "wrongServer"],
    ["an issuer with a slash more", { issuer: at + "/" }, "wrongServer"],
    ["another server's sign-in page", { authorization_endpoint: "https://evil.example/oauth/authorize" }, "wrongServer"],
    ["a sign-in page on a longer host", { authorization_endpoint: at + ".evil.example/oauth/authorize" }, "wrongServer"],
    ["another server's token address", { token_endpoint: "https://evil.example/t" }, "wrongServer"],
    ["an address we never heard of, elsewhere", { new_endpoint: "https://evil.example/n" }, "wrongServer"],
    ["app sign-in off", { mailroom_app_sign_in: undefined }, "notMailroom"],
    ["app sign-in as a word", { mailroom_app_sign_in: "true" }, "notMailroom"],
    ["no sign-in page", { authorization_endpoint: undefined }, "notMailroom"],
    ["no issuer", { issuer: undefined }, "notMailroom"],
  ])("%s", async (_what, change, want) => {
    web[at + OAUTH] = json(metadata(at, change));
    expect(await refusal("mail.example.com")).toBe(want);
  });

  it.each([
    ["nothing there", status(404), "notMailroom"],
    ["a page", () => new Response("<html>"), "notMailroom"],
    ["null", json(null), "notMailroom"],
    ["a redirect", redirect("https://evil.example" + OAUTH), "unreachable"],
    ["a fault", status(502), "unreachable"],
  ])("%s", async (_what, answer, want) => {
    web[at + OAUTH] = answer;
    expect(await refusal("mail.example.com")).toBe(want);
  });

  it("refuses an answer that a transport fetched from elsewhere anyway", async () => {
    web[at + OAUTH] = () => {
      const res = new Response(JSON.stringify(metadata(at)));
      Object.defineProperty(res, "url", { value: "https://evil.example/x" });
      return res;
    };
    expect(await refusal("mail.example.com")).toBe("unreachable");
  });
});

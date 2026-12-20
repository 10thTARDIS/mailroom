// SPDX-License-Identifier: AGPL-3.0-only
// @vitest-environment jsdom

// FOLLOWING A FLAGGED LINK LANDS ON THE WARNING PAGE FIRST (ADR-063, #319).
//
// The two halves are exercised against each other. The message pane (HtmlBody)
// renders real server output into the sandboxed frame's srcdoc; the anchor a
// reader would click is read back out of that document; the address a click
// navigates to is the anchor's resolved href, which is parsed as this app's own
// route and rendered by the real GoRoute over a client that answers like the
// server's Email/get. The fixture strings below are the server's own output
// (internal/api guardedValue on a seeded hostile body), not a hand-made guess at
// its format: with `userinfo` set to WARN, then with no signal set.
//
// ⚠ jsdom does not navigate and does not turn Enter on a focused link into a
// click, so "a click, or Enter" is asserted as what both are in a browser: the
// link's resolved address. The browser lane (scripts/a11y-check.cjs) is the one
// that presses keys.
//
// NEGATIVE CONTROL: the same assertion run over the page the server returns when
// NO signal warns goes red (the rewrite does not happen, so the link goes
// straight to its destination), which is what shows the assertion can observe
// the failure it excludes.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { flushSync } from "react-dom";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";

const emailGet = vi.fn();
// STABLE OBJECTS, as the real provider's are: a client that changed on every
// render would restart the page's read on every render.
const app = {
  client: {
    fetchInlineImage: vi.fn(),
    imageProxyEnabled: () => false,
    blobUrl: () => "",
    fetchProxiedImage: vi.fn(),
    emailGet,
  },
  actions: new Proxy({}, { get: () => vi.fn(async () => true) }),
};
const mailState = { remoteAllows: {}, accountId: "A1", conn: "online" };
vi.mock("../state", () => ({
  useApp: () => app,
  useMailState: () => mailState,
  useAuthGuard: () => {},
}));
vi.mock("./shellContext", () => ({ useShell: () => ({ openViewer: vi.fn() }) }));

import { parseRoute } from "../../core/routes";
import { GoRoute } from "./routes/GoRoute";
import { HtmlBody } from "./ThreadPane";

const EMAIL = "01J0EXAMPLEEMAIL00000001";
const ORIGIN = window.location.origin;

/** Server output, userinfo = WARN: the first anchor is the rewritten one. */
const GUARDED =
  `<p><a href="/go/${EMAIL}/1/0" target="_blank" rel="noopener noreferrer nofollow">Sign in</a> ` +
  `<a href="https://www.example.com/news" target="_blank" rel="noopener noreferrer nofollow">Read more</a></p>\n`;
/** Server output for the same body with NO signal set to warn. */
const UNGUARDED =
  `<p><a href="https://bank.example@evil.example.net/login" target="_blank" rel="noopener noreferrer nofollow">Sign in</a> ` +
  `<a href="https://www.example.com/news" target="_blank" rel="noopener noreferrer nofollow">Read more</a></p>\n`;

const ENTRY = {
  partId: "1",
  type: "text/html",
  index: 0,
  href: "https://bank.example@evil.example.net/login",
  host: "evil.example.net",
  domain: "example.net",
  findings: [{ signal: "userinfo", strength: "warn" }],
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
  emailGet.mockReset();
  window.location.hash = "";
  globalThis.ResizeObserver = class {
    observe(): void {}
    disconnect(): void {}
    unobserve(): void {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia = ((q: string) => ({
    matches: false,
    media: q,
    addEventListener: () => {},
    removeEventListener: () => {},
  })) as unknown as typeof window.matchMedia;
});

afterEach(() => {
  flushSync(() => root.unmount());
  host.remove();
});

function mountBody(html: string): { frame: HTMLIFrameElement; doc: Document } {
  flushSync(() =>
    root.render(
      <HtmlBody
        html={html}
        title="A message"
        htmlParts={undefined}
        attachments={undefined}
        scan={null}
        senderAddress="news@example.com"
        messageId={EMAIL}
      />,
    ),
  );
  const frame = host.querySelector("iframe") as HTMLIFrameElement;
  const doc = new DOMParser().parseFromString(frame.getAttribute("srcdoc") ?? "", "text/html");
  return { frame, doc };
}

/** Where a click on (or Enter on) the first link takes the browser, resolved the
 * way the frame resolves it, and the route that address is in this app. */
function firstLinkTarget(html: string): { url: URL; page: string } {
  const { doc } = mountBody(html);
  const a = doc.querySelector("a") as HTMLAnchorElement;
  const url = new URL(a.getAttribute("href") as string, ORIGIN);
  const route = url.origin === ORIGIN ? parseRoute(url.hash) : null;
  return { url, page: route ? route.page : "elsewhere" };
}

async function openWarning(hash: string): Promise<void> {
  flushSync(() => root.unmount());
  root = createRoot(host);
  window.location.hash = hash;
  flushSync(() => root.render(<GoRoute />));
  // The page is ready when it has stopped saying "checking" and shown a heading.
  await vi.waitFor(() => expect(host.querySelector(".go-page h1")).not.toBeNull());
}

describe("a flagged link lands on the warning page first", () => {
  it("points the link at this app's warning page, with no part of the destination", () => {
    const { url, page } = firstLinkTarget(GUARDED);
    expect(page).toBe("go");
    expect(url.origin).toBe(ORIGIN);
    expect(url.hash).toBe(`#/go/${EMAIL}/1/0`);
    expect(url.href).not.toContain("evil.example");
    expect(url.href).not.toContain("bank.example");
  });

  it("leaves an unflagged link's address exactly as the server sent it", () => {
    const { doc } = mountBody(GUARDED);
    const second = doc.querySelectorAll("a")[1] as HTMLAnchorElement;
    expect(second.getAttribute("href")).toBe("https://www.example.com/news");
  });

  it("says once, above the message, that some links will be shown first", () => {
    mountBody(GUARDED);
    const note = host.querySelector(".link-guard-note");
    expect(note?.textContent).toMatch(/Mailroom will show you where before you leave/);
    expect(note?.textContent ?? "").not.toMatch(/phish|suspicious|international|punycode/i);
  });

  it("draws no note, and no marker style, when nothing is flagged", () => {
    const { frame } = mountBody(UNGUARDED);
    expect(host.querySelector(".link-guard-note")).toBeNull();
    expect(frame.getAttribute("srcdoc")).not.toContain("::after");
  });

  it("marks the flagged link quietly, by the address the rewrite writes", () => {
    const { frame } = mountBody(GUARDED);
    expect(frame.getAttribute("srcdoc")).toContain(`a[href^="${ORIGIN}/#/go/"]::after`);
  });

  it("opens the real destination only from the page, never by itself", async () => {
    const { url } = firstLinkTarget(GUARDED);
    emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: [ENTRY] }], notFound: [] });
    await openWarning(url.hash);

    expect(emailGet).toHaveBeenCalledWith({ accountId: "A1", ids: [EMAIL], properties: ["id", "linkFindings"] });
    expect(host.querySelector("h1")?.textContent).toBe("Check where this link goes");
    expect(host.querySelector(".go-domain")?.textContent).toBe("example.net");
    expect(host.querySelector(".go-url")?.textContent).toBe(ENTRY.href);
    expect(host.textContent).toMatch(/name in front of the website/);

    const open = Array.from(host.querySelectorAll("a")).find((a) => /anyway/.test(a.textContent ?? ""));
    expect(open?.getAttribute("href")).toBe(ENTRY.href);
    expect(open?.getAttribute("rel")).toBe("noopener noreferrer");
    expect(open?.getAttribute("referrerpolicy")).toBe("no-referrer");
    // Nothing navigated on its own: the page is still ours.
    expect(window.location.hash).toBe(url.hash);
    // Back is the default: it has focus, and it is the primary control.
    const back = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "Back to the message");
    expect(document.activeElement).toBe(back);
    expect(back?.className).toContain("button-primary");
  });

  it("NEGATIVE CONTROL: with no WARN signal the link goes straight there, and the assertion sees it", () => {
    const { url, page } = firstLinkTarget(UNGUARDED);
    expect(page).toBe("elsewhere");
    expect(url.hostname).toBe("evil.example.net");
    // The very check the first test makes, run over this page, must fail.
    expect(() => expect(page).toBe("go")).toThrow();
  });
});

describe("the page's own controls", () => {
  const found = async (): Promise<void> => {
    emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: [ENTRY] }], notFound: [] });
    await openWarning(`#/go/${EMAIL}/1/0`);
  };

  it("Back goes to the message in Mailroom", async () => {
    await found();
    const back = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "Back to the message");
    flushSync(() => (back as HTMLButtonElement).click());
    expect(parseRoute(window.location.hash)).toMatchObject({ page: "inbox", m: EMAIL });
  });

  it("Escape is Back", async () => {
    await found();
    flushSync(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    });
    expect(parseRoute(window.location.hash)).toMatchObject({ page: "inbox", m: EMAIL });
  });

  it("takes no address from its own URL", async () => {
    emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: [ENTRY] }], notFound: [] });
    await openWarning(`#/go/${EMAIL}/1/0?u=https%3A%2F%2Fattacker.example%2F&url=https://attacker.example/`);
    expect(new XMLSerializer().serializeToString(host)).not.toContain("attacker.example");
  });

  it("shows the decoded and the wire form of an international name, without accusing it", async () => {
    const idn = {
      ...ENTRY,
      href: "https://xn--bcher-kva.example/",
      host: "bücher.example",
      domain: "xn--bcher-kva.example",
      findings: [{ signal: "punycode", strength: "annotate" }],
    };
    emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: [idn] }], notFound: [] });
    await openWarning(`#/go/${EMAIL}/1/0`);
    expect(host.querySelector(".go-wire")?.textContent).toContain("xn--bcher-kva.example");
    expect(host.querySelector(".go-host")?.textContent).toBe("bücher.example");
    expect(host.textContent).toMatch(/normal for many sites/);
    expect(host.textContent ?? "").not.toMatch(/phish|suspicious|fake|danger/i);
  });

  it("does not show a wire form when it is the same", async () => {
    await found();
    expect(host.querySelector(".go-wire")).toBeNull();
  });
});

describe("a link that is not there", () => {
  const cases: Array<[string, () => void, string]> = [
    [
      "an out-of-range index",
      () => emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: [ENTRY] }], notFound: [] }),
      `#/go/${EMAIL}/1/9`,
    ],
    [
      "an unknown or deleted message",
      () => emailGet.mockResolvedValue({ list: [], notFound: [EMAIL] }),
      `#/go/${EMAIL}/1/0`,
    ],
    [
      "a part the message does not have",
      () => emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: [ENTRY] }], notFound: [] }),
      `#/go/${EMAIL}/2/0`,
    ],
    ["a message whose bytes could not be read", () => emailGet.mockResolvedValue({ list: [{ id: EMAIL, linkFindings: null }], notFound: [] }), `#/go/${EMAIL}/1/0`],
    ["a mangled address", () => emailGet.mockResolvedValue({ list: [], notFound: [] }), "#/go/x"],
  ];
  for (const [name, arrange, hash] of cases) {
    it(`${name} says so plainly, offers Back and nothing to open`, async () => {
      arrange();
      await openWarning(hash);
      expect(host.querySelector("h1")?.textContent).toBe("This link could not be found");
      expect(Array.from(host.querySelectorAll("a"))).toHaveLength(0);
      const back = Array.from(host.querySelectorAll("button")).find((b) => b.textContent === "Back to the message");
      expect(document.activeElement).toBe(back);
    });
  }

  it("a read that fails is not called 'not found', and still opens nothing", async () => {
    emailGet.mockRejectedValue(new Error("network"));
    await openWarning(`#/go/${EMAIL}/1/0`);
    expect(host.querySelector("h1")?.textContent).toBe("This link could not be checked right now");
    expect(host.querySelectorAll("a")).toHaveLength(0);
  });
});

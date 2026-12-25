// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import {
  addressLines,
  birthdayFields,
  birthdayValue,
  detailDraftOf,
  detailInput,
  newDetailDraft,
  phoneHref,
  sameDetails,
  webAddress,
} from "./contactDetails";
import type { ContactDetail, PostalAddress } from "./jmap/types";

const HOME: PostalAddress = {
  poBox: "",
  extended: "",
  street: "1 Main St\nFlat 2",
  locality: "Springfield",
  region: "",
  postalCode: "00000",
  country: "Example",
};
const READ: ContactDetail[] = [
  { id: "d1", kind: "phone", label: "work", value: "+1 555 0100", address: null },
  { id: "d2", kind: "address", label: "", value: "1 Main St Flat 2, Springfield, 00000, Example", address: HOME },
  { id: "d3", kind: "birthday", label: "", value: "--02-29", address: null },
];

describe("contact details", () => {
  it("sends an unchanged entry back as it was read, with its id", () => {
    const phone = detailInput(detailDraftOf(READ[0]!));
    expect(phone).toEqual({ ok: true, value: { id: "d1", kind: "phone", label: "work", value: "+1 555 0100" } });
    const address = detailInput(detailDraftOf(READ[1]!));
    expect(address.ok && address.value.address).toEqual(HOME);
    const birthday = detailInput(detailDraftOf(READ[2]!));
    expect(birthday.ok && birthday.value.value).toBe("--02-29");
  });

  it("a new entry has no id", () => {
    const r = detailInput({ ...newDetailDraft("title"), value: " Engineer " });
    expect(r).toEqual({ ok: true, value: { kind: "title", label: "", value: "Engineer" } });
  });

  it("says what is wrong with an entry the server would refuse", () => {
    const problem = (d: ReturnType<typeof newDetailDraft>): string => {
      const r = detailInput(d);
      return r.ok ? "none" : r.problem;
    };
    for (const kind of ["phone", "address", "url", "birthday", "note"] as const) {
      expect(problem(newDetailDraft(kind))).toBe("empty");
    }
    expect(problem({ ...newDetailDraft("phone"), value: "1".repeat(1001) })).toBe("tooLong");
    expect(problem({ ...newDetailDraft("note"), value: "n".repeat(4000) })).toBe("none");
    expect(problem({ ...newDetailDraft("note"), value: "n".repeat(4001) })).toBe("tooLong");
    expect(problem({ ...newDetailDraft("phone"), value: "1", label: "l".repeat(61) })).toBe("labelTooLong");
    expect(problem({ ...newDetailDraft("url"), value: "javascript:alert(1)" })).toBe("notALink");
    expect(problem({ ...newDetailDraft("birthday"), birthday: { year: "2023", month: "2", day: "29" } })).toBe("notADay");
  });

  it("reads and writes a birthday with and without its year", () => {
    expect(birthdayFields("1990-12-31")).toEqual({ year: "1990", month: "12", day: "31" });
    expect(birthdayFields("--02-09")).toEqual({ year: "", month: "2", day: "9" });
    expect(birthdayFields("soon")).toBeNull();
    expect(birthdayValue({ year: "0099", month: "2", day: "9" })).toBe("0099-02-09");
    expect(birthdayValue({ year: "", month: "2", day: "29" })).toBe("--02-29");
    expect(birthdayValue({ year: "", month: "2", day: "30" })).toBeNull();
    expect(birthdayValue({ year: "90", month: "2", day: "3" })).toBeNull();
    expect(birthdayValue({ year: "", month: "", day: "3" })).toBeNull();
  });

  it("completes a web address and refuses other schemes", () => {
    expect(webAddress("example.com/me")).toBe("https://example.com/me");
    expect(webAddress("example.com:8080/me")).toBe("https://example.com:8080/me");
    expect(webAddress("http://example.com")).toBe("http://example.com");
    for (const bad of ["javascript:alert(1)", "data:text/html,x", "mailto:a@example.com", "", "two words"]) {
      expect(webAddress(bad)).toBeNull();
    }
  });

  it("links a phone number, without its extension", () => {
    expect(phoneHref("+1 (555) 0100")).toBe("tel:+15550100");
    expect(phoneHref("555 0100 ext. 12")).toBe("tel:5550100");
    expect(phoneHref("ask reception")).toBeNull();
    expect(phoneHref("1-800-EXAMPLE")).toBeNull();
  });

  it("shows an address as lines, without hidden direction characters", () => {
    expect(addressLines({ ...HOME, country: "Exam\u202eple" })).toEqual(["1 Main St", "Flat 2", "Springfield 00000", "Example"]);
  });

  it("tells a changed list from the same one", () => {
    expect(sameDetails(READ, READ.map((d) => ({ ...d })))).toBe(true);
    expect(sameDetails(READ, READ.slice(1))).toBe(false);
    expect(sameDetails(READ, [READ[0]!, { ...READ[1]!, address: { ...HOME, street: "2 Main St" } }, READ[2]!])).toBe(false);
  });
});

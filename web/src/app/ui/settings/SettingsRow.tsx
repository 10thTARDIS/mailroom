// SPDX-License-Identifier: AGPL-3.0-only

// ONE PANEL OF THE SETTINGS PAGE (#374 increment 2; a card since v1.105 beta 4).
//
// The shape is the same every time, which is the point: name, scope, a state line
// of FACTS, and the controls — ALL OF IT ON SCREEN. Until beta 3 a row was a
// disclosure (a heading that opened its body, and a "more" under that that opened
// the rarer controls); both are gone, because a setting that is important enough
// to be in Settings is important enough to be read at first glance, and anything
// folded away is something a reader has to know to look for. There is no
// `<details>`, no `aria-expanded` and no "more" in this file or anywhere under
// Settings, and the accessibility lane fails the build if one comes back.
//
// A FACT THAT IS NOT MEASURED IS NOT A FACT, and this component cannot fix that —
// it renders what it is handed. The rule lives at each call site (SettingsRoute
// builds the facts) and it is worth restating here because it is the difference
// between this page being trustworthy and being decorative: `0` is a claim, and a
// claim about a number nobody has counted yet is the #159/#176 failure. A row
// that has not loaded its facts hands over FEWER facts, never a zero.

import type { ReactNode } from "react";
import type { JSX } from "react";

import { Scope } from "./Scope";
import type { SettingsScope } from "./Scope";

/**
 * One clause of a row's state line.
 *
 * `tone: "warn"` is for a fact that is a PROBLEM — an account whose credentials
 * were rejected, a sweep that is switched off while areas are configured for it.
 * It is a tone on top of words that already say so, never instead of them
 * (spec's WCAG 1.4.1 rule, and the same discipline as .health-dot).
 */
export interface StateFact {
  text: string;
  tone?: "warn";
}

/** The state line as one string — what the search matches on, and what a reader
 * would see if the tones were stripped. Built from the same facts that are
 * rendered, so the two cannot describe different states. */
export function factsText(facts: readonly StateFact[]): string {
  return facts.map((f) => f.text).join(" · ");
}

/**
 * A panel of the Settings page: a card in the section's grid. EVERY PANEL HAS THE SAME
 * ANATOMY (web/STYLE.md "Panel anatomy"): a title, then an optional one-line
 * description, then who it applies to and what state it is in (the meta lines), then
 * the controls. The title is always there, including on the first panel of a section;
 * it is a different phrase from the section's own heading, because saying the same
 * words twice in a row is what made the first panel look untitled.
 *
 * `wide` makes the card take the whole row of the grid — for the things that are
 * tables or long lists and would be cramped in one column of it. Its body keeps the
 * id `setting-body-<id>`, which the accessibility lane and the deep links address.
 */
export function SettingsPanel({
  id,
  title,
  description,
  scopes,
  facts,
  wide,
  blocks,
  narrow,
  children,
}: {
  id: string;
  /** The panel's name: an `h3`. Required, so no panel can be built without one. */
  title: string;
  /** One line under the title, in help text. Optional. */
  description?: string;
  scopes?: readonly SettingsScope[];
  facts?: readonly StateFact[];
  wide?: boolean;
  /** The body is several independent groups: lay them out as a grid inside the card. */
  blocks?: boolean;
  /** One column of prose and a few controls: the card is capped rather than stretched. */
  narrow?: boolean;
  children?: ReactNode;
}): JSX.Element {
  const stated = facts ?? [];
  return (
    <section
      className={`setting setting-static${wide ? " is-wide" : ""}${narrow ? " is-narrow" : ""}`}
      aria-labelledby={`setting-h-${id}`}
    >
      <h3 className="setting-heading" id={`setting-h-${id}`}>
        <span className="setting-name">{title}</span>
      </h3>
      {description ? <p className="setting-desc">{description}</p> : null}
      {scopes && scopes.length > 0 ? <Scope scopes={scopes} /> : null}
      {stated.length > 0 ? (
        <p className="setting-state">
          {stated.map((fact, i) => (
            <span key={`${i}-${fact.text}`} className="setting-fact-item">
              {i > 0 ? <span className="setting-sep" aria-hidden="true"> · </span> : null}
              <span className={fact.tone === "warn" ? "setting-fact is-warn" : "setting-fact"}>
                {fact.text}
              </span>
            </span>
          ))}
        </p>
      ) : null}
      <div className={blocks ? "setting-body setting-blocks" : "setting-body"} id={`setting-body-${id}`}>
        {children}
      </div>
    </section>
  );
}

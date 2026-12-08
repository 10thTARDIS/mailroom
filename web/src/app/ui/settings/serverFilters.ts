// SPDX-License-Identifier: AGPL-3.0-only

// SERVER FILTERS (#29, ADR-057): the pure half of the Settings part — the
// editable draft, its conversion to the whole-list patch /set takes, list
// edits (add, remove, reorder), and the status sentence. No DOM, so it is
// tested without one.
//
// THE DRAFT IS THE WHOLE LIST. /set replaces an account's list as a whole (a
// list runs in order, so a partial patch has no meaning), so the draft holds
// every filter and `toPatch` sends every filter, each with `isEnabled`.

import type {
  ServerFilter,
  ServerFilterCondition,
  ServerFilterField,
  ServerFilterOp,
  ServerFilters,
} from "@mailroom/client-core/jmap";
import { t } from "../../i18n";

export interface ConditionDraft {
  key: string;
  field: ServerFilterField;
  headerName: string;
  op: ServerFilterOp;
  value: string;
}

export interface FilterDraft {
  /** A React key that survives reordering; never sent. */
  key: string;
  /** The server's id, or "" for a filter not saved yet. */
  id: string;
  name: string;
  isEnabled: boolean;
  match: "all" | "any";
  conditions: ConditionDraft[];
  move: boolean;
  /** The folder a move goes to ("" until chosen). */
  mailboxId: string;
  markRead: boolean;
  flag: boolean;
  stop: boolean;
  needsFolder: boolean;
}

export const FIELDS: readonly ServerFilterField[] = ["from", "toCc", "subject", "listId", "header"];
export const OPS: readonly ServerFilterOp[] = ["contains", "is", "endsWith"];

let counter = 0;
/** A fresh React key. */
export function nextKey(): string {
  counter += 1;
  return `k${counter}`;
}

export function newCondition(): ConditionDraft {
  return { key: nextKey(), field: "from", headerName: "", op: "contains", value: "" };
}

/** A new filter. A new MOVE also stops: without it, a later filter that moves
 * the same message puts a second copy in its folder. */
export function newFilter(): FilterDraft {
  return {
    key: nextKey(),
    id: "",
    name: "",
    isEnabled: true,
    match: "all",
    conditions: [newCondition()],
    move: false,
    mailboxId: "",
    markRead: false,
    flag: false,
    stop: false,
    needsFolder: false,
  };
}

/** Ticking Move on ticks Stop too (a new Move defaults to stopping); the person may untick it. */
export function setMove(f: FilterDraft, on: boolean): FilterDraft {
  return on ? { ...f, move: true, stop: true } : { ...f, move: false };
}

export function draftFrom(f: ServerFilter): FilterDraft {
  const move = f.actions.find((a) => a.type === "move");
  return {
    key: nextKey(),
    id: f.id,
    name: f.name,
    isEnabled: f.isEnabled,
    match: f.match,
    conditions: f.conditions.map((c) => ({ key: nextKey(), ...c })),
    move: move !== undefined,
    mailboxId: move?.mailboxId ?? "",
    markRead: f.actions.some((a) => a.type === "markRead"),
    flag: f.actions.some((a) => a.type === "flag"),
    stop: f.actions.some((a) => a.type === "stop"),
    needsFolder: f.needsFolder === true,
  };
}

export function draftsFrom(o: ServerFilters): FilterDraft[] {
  return o.filters.map(draftFrom);
}

/** The filter as /set takes it: every field present, `isEnabled` always. */
export function toFilter(d: FilterDraft): ServerFilter {
  const actions: ServerFilter["actions"] = [];
  if (d.move) actions.push({ type: "move", mailboxId: d.mailboxId });
  if (d.markRead) actions.push({ type: "markRead" });
  if (d.flag) actions.push({ type: "flag" });
  if (d.stop) actions.push({ type: "stop" });
  const conditions: ServerFilterCondition[] = d.conditions.map((c) => ({
    field: c.field,
    headerName: c.field === "header" ? c.headerName : "",
    op: c.op,
    value: c.value,
  }));
  return { id: d.id, name: d.name, isEnabled: d.isEnabled, match: d.match, conditions, actions };
}

/** The whole ordered list, as the patch's `filters`. */
export function toPatch(drafts: FilterDraft[]): ServerFilter[] {
  return drafts.map(toFilter);
}

/** The form's own checks, so an obviously unfinished filter is named before a request. */
export function problem(drafts: FilterDraft[], folderIds: ReadonlySet<string>): string | null {
  for (let i = 0; i < drafts.length; i++) {
    const d = drafts[i]!;
    const label = d.name.trim() || t("sf.filterN", { n: String(i + 1) });
    if (d.conditions.length === 0) return t("sf.err.noCondition", { name: label });
    if (d.conditions.some((c) => c.value.trim() === "")) return t("sf.err.emptyValue", { name: label });
    if (d.conditions.some((c) => c.field === "header" && c.headerName.trim() === "")) {
      return t("sf.err.emptyHeader", { name: label });
    }
    if (!d.move && !d.markRead && !d.flag && !d.stop) return t("sf.err.noAction", { name: label });
    if (d.move && !folderIds.has(d.mailboxId)) return t("sf.err.noFolder", { name: label });
  }
  return null;
}

/** A new array with the item at `from` moved to `to` (clamped); the same array when nothing moves. */
export function moveItem<T>(list: T[], from: number, to: number): T[] {
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) return list;
  const out = list.slice();
  const [x] = out.splice(from, 1);
  out.splice(to, 0, x as T);
  return out;
}

/** Whether the draft differs from what the server holds (as /set would send it). */
export function isDirty(drafts: FilterDraft[], saved: ServerFilters): boolean {
  const a = JSON.stringify(toPatch(drafts));
  const b = JSON.stringify(toPatch(draftsFrom(saved)));
  return a !== b;
}

/** The status sentence for one account, and whether it is a warning. */
export function statusLine(o: ServerFilters): { text: string; warn: boolean } {
  if (!o.isSupported) return { text: t("sf.unsupported", { reason: o.unsupportedReason ?? "" }), warn: false };
  switch (o.serverState) {
    case "active":
      return { text: t("sf.state.active"), warn: false };
    case "not_on_server":
      return { text: `${o.serverDetail || t("sf.state.not_on_server")} ${t("sf.state.not_on_server.todo")}`, warn: true };
    case "displaced":
      return { text: `${o.serverDetail || t("sf.state.displaced")} ${t("sf.state.displaced.todo")}`, warn: true };
    case "missing":
    case "modified":
    case "error":
      return { text: o.serverDetail || t(`sf.state.${o.serverState}`), warn: true };
    default:
      return { text: o.serverDetail || t("sf.state.off"), warn: false };
  }
}

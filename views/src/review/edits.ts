import type { PageNode } from "../shared/page.ts";
import type { ToolResult } from "../shared/result.ts";

/** One passage an edit changed. Mirrors Change in internal/pageview/edits.go. */
export interface Change {
  kind: "added" | "removed" | "changed";
  section?: string;
  whole?: boolean;
  details?: boolean;
  nodes: PageNode[];
  before: string;
  after: string;
}

/** What wiki_show_edits returns. */
export interface Edits {
  path: string;
  title: string;
  receipt: string;
  /** The page's source between the changes: one more item than there are changes. */
  same: string[];
  changes: Change[];
}

export function isEdits(value: unknown): value is Edits {
  const edits = value as Edits | null | undefined;
  return (
    typeof edits === "object" &&
    edits !== null &&
    typeof edits.path === "string" &&
    typeof edits.title === "string" &&
    typeof edits.receipt === "string" &&
    Array.isArray(edits.changes) &&
    Array.isArray(edits.same) &&
    edits.same.length === edits.changes.length + 1 &&
    edits.changes.every((c) => typeof c?.before === "string" && typeof c.after === "string" && Array.isArray(c.nodes))
  );
}

export interface Operation {
  find: string;
  replace: string;
  unique: true;
}

/** The operations that take the page from one set of undone changes to another. */
export function operations(edits: Edits, from: boolean[], to: boolean[]): Operation[] {
  const state = [...from];
  const out: Operation[] = [];
  const text = (i: number, undone: boolean) => edits.changes[i]![undone ? "before" : "after"];
  for (let i = 0; i < state.length; i++) {
    if (state[i] === to[i]) continue;
    let start = 0;
    let page = "";
    edits.same.forEach((same, n) => {
      page += same;
      if (n === i) start = page.length;
      if (n < state.length) page += text(n, state[n]!);
    });
    out.push(replaceAt(page, start, text(i, state[i]!).length, text(i, to[i]!)));
    state[i] = to[i]!;
  }
  return out;
}

/**
 * An edit that changes only the text at start. The find string has to occur once
 * on the page, so whole lines around it are added until it does.
 */
function replaceAt(page: string, start: number, length: number, replacement: string): Operation {
  const lineStart = (at: number) => page.lastIndexOf("\n", at - 1) + 1;
  const lineEnd = (at: number) => {
    const end = page.indexOf("\n", at);
    return end < 0 ? page.length : end + 1;
  };
  const end = start + length;
  let from = lineStart(start);
  let to = lineEnd(end);
  while ((from > 0 || to < page.length) && !once(page, page.slice(from, to))) {
    from = lineStart(Math.max(0, from - 1));
    to = lineEnd(to);
  }
  return { find: page.slice(from, to), replace: page.slice(from, start) + replacement + page.slice(end, to), unique: true };
}

function once(page: string, part: string): boolean {
  const at = page.indexOf(part);
  return part !== "" && page.indexOf(part, at + 1) < 0;
}

/** The receipt in a wiki_edit result. It is in a block of its own, after the page. */
export function receiptOf(result: ToolResult): string | null {
  const blocks = (result.content ?? []).map((block) => block.text ?? "").reverse();
  for (const text of blocks) {
    const found = /^Receipt: (\S+)/.exec(text);
    if (found) return found[1]!;
  }
  return null;
}

/** What happened, and where on the page. */
export function label(change: Change): string {
  const { kind, section, whole, details } = change;
  if (details) return "Changed the page details";
  const where = section ? `“${section}”` : "the top of the page";
  if (kind === "changed") return section ? `Changed ${where}` : `Changed at ${where}`;
  const verb = kind === "added" ? "Added" : "Removed";
  if (whole) return `${verb} ${where}`;
  return `${verb} ${kind === "removed" ? "from" : section ? "to" : "at"} ${where}`;
}

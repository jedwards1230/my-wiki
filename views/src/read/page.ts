/**
 * The page wiki_show returns. Mirrors internal/pageview/tree.go, which explains
 * the fields. It holds no HTML, only text and named elements.
 */
export type PageNode = string | PageElement;

export interface PageElement {
  t: string;
  c?: PageNode[];
  id?: string;
  page?: string;
  hash?: string;
  href?: string;
  missing?: boolean;
  name?: string;
  kind?: string;
  align?: string;
  start?: number;
  checked?: boolean;
  find?: string;
  replace?: string;
}

export interface Section {
  id?: string;
  title: string;
  nodes: PageNode[];
}

export interface Page {
  path: string;
  title: string;
  date?: string;
  intro: PageNode[];
  sections: Section[];
  truncated?: boolean;
}

export function isPage(value: unknown): value is Page {
  const page = value as Page | null | undefined;
  return (
    typeof page === "object" &&
    page !== null &&
    typeof page.path === "string" &&
    typeof page.title === "string" &&
    Array.isArray(page.intro) &&
    Array.isArray(page.sections) &&
    page.sections.every((s) => typeof s?.title === "string" && Array.isArray(s.nodes))
  );
}

/** Where an anchor is: a section's index, -1 for the intro, null when nowhere. */
export function sectionOf(page: Page, anchor: string): number | null {
  const at = page.sections.findIndex((s) => s.id === anchor || holds(s.nodes, anchor));
  if (at >= 0) return at;
  return holds(page.intro, anchor) ? -1 : null;
}

function holds(nodes: PageNode[], anchor: string): boolean {
  return nodes.some((n) => typeof n === "object" && (n.id === anchor || holds(n.c ?? [], anchor)));
}

/** "2026-03-14" as "14 Mar 2026"; anything else as it is. */
export function day(date: string): string {
  const parsed = /^\d{4}-\d{2}-\d{2}$/.test(date) ? new Date(`${date}T00:00:00Z`) : null;
  if (!parsed || Number.isNaN(parsed.getTime())) return date;
  return parsed.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}

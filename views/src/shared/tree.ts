import { el, icon, type Kid } from "./dom.ts";
import type { PageElement, PageNode } from "./page.ts";

/** What the nodes of a page can do. A missing action draws plain text instead. */
export interface Actions {
  open?(page: string, hash?: string): void;
  jump?(hash: string): void;
  missing?(name: string): void;
  link?(url: string): void;
  tick?(task: PageElement, box: HTMLInputElement): void;
}

// The server only sends elements from its own list. This one is checked again
// here, so a mistake there can't put an unexpected element on the page.
const PLAIN = new Set(
  ("p ul ol li dl dt dd blockquote hr br pre code strong b em i u s del ins mark small sub sup kbd abbr " +
    "thead tbody tfoot tr th td details summary").split(" "),
);
const SAFE_LINK = /^(https?:\/\/|mailto:)/i;
const NUMBER = /^\d[\d,]*(\.\d+)?\s?(%|[a-z°]{1,3})?$/i;

const PICTURE = "M2 3h12v10H2zM2 11l3.5-3.5 3 3 2-2L14 12M10 6h.01";
const SHEET = "M4 2h5l3 3v9H4zM9 2v3h3";

export function draw(nodes: PageNode[], actions: Actions): Kid[] {
  return nodes.flatMap((node) => {
    if (typeof node === "string") return node;
    if (typeof node?.t !== "string") return [];
    const drawn = drawElement(node, actions);
    const first = drawn[0];
    if (node.id && first && typeof first !== "string") (first as HTMLElement).dataset.anchor = node.id;
    return drawn;
  });
}

function drawElement(node: PageElement, actions: Actions): Kid[] {
  const kids = () => draw(node.c ?? [], actions);
  switch (node.t) {
    case "a":
      return [link(node, kids(), actions)];
    case "file":
      return [file(node, actions)];
    case "note":
      return [el("aside", {}, node.name && el("strong", {}, node.name), ...kids())];
    case "was": // what an edit removed and added, see internal/pageview/diff.go
      return [el("del", { class: "was" }, ...kids())];
    case "now":
      return [el("ins", { class: "now" }, ...kids())];
    case "task":
      return [checkbox(node, "", actions)];
    case "li":
      return [item(node, actions)];
    case "ul": {
      const list = el("ul", {}, ...kids());
      if (list.querySelector(":scope > .task")) list.className = "tasks";
      return [list];
    }
    case "ol":
      return [el("ol", { start: node.start }, ...kids())];
    case "table": {
      const table = el("table", {}, ...kids());
      alignNumbers(table);
      return [el("div", { class: "table" }, table)];
    }
    case "th":
    case "td":
      return [el(node.t, { class: node.align ? `to-${node.align}` : null }, ...kids())];
    case "h1":
    case "h2":
    case "h3":
    case "h4":
    case "h5":
    case "h6": {
      // The page title is an h2 and a section an h3.
      const level = Math.min(6, Math.max(4, Number(node.t[1]) + 1)) as 4 | 5 | 6;
      return [el(`h${level}`, {}, ...kids())];
    }
  }
  if (PLAIN.has(node.t)) return [el(node.t as "p", {}, ...kids())];
  return kids();
}

/**
 * Something that acts like a link. It has no href: following one would replace
 * the app inside its frame, so every address goes through the client.
 */
function link(node: PageElement, kids: Kid[], actions: Actions): HTMLElement {
  const { page, hash, href } = node;
  if (node.missing) {
    const missing = actions.missing;
    if (missing) return pressable("wl gone", "Not written yet", kids, (self) => missing(self.textContent ?? ""));
  }
  if (page) {
    const open = actions.open;
    if (open) return pressable("wl", null, kids, () => open(page, hash));
  } else if (hash) {
    const jump = actions.jump;
    if (jump) return pressable("wl", null, kids, () => jump(hash));
  } else if (href && SAFE_LINK.test(href)) {
    const go = actions.link;
    if (go) return pressable("wl", href, kids, () => go(href));
    return el("span", { title: href }, ...kids);
  }
  return el("span", {}, ...kids);
}

function pressable(cls: string, title: string | null, kids: Kid[], act: (self: HTMLElement) => void): HTMLElement {
  const node = el("a", { class: cls, role: "link", tabindex: 0, title }, ...kids);
  node.addEventListener("click", () => act(node));
  node.addEventListener("keydown", (event) => {
    if (event.key === "Enter") act(node);
  });
  return node;
}

/** Stands in for an image or other media, which the app has no way to load. */
function file(node: PageElement, actions: Actions): HTMLElement {
  const kind = node.kind === "image" || node.kind === "video" || node.kind === "audio" ? node.kind : "file";
  const name = node.name || `Unnamed ${kind}`;
  const alt = draw(node.c ?? [], actions);
  return el(
    "span",
    { class: "file" },
    icon(kind === "image" ? PICTURE : SHEET),
    el(
      "span",
      {},
      node.href ? link({ t: "a", href: node.href }, [name], actions) : name,
      alt.length > 0 && el("small", {}, ...alt),
      el("small", {}, `${kind[0]!.toUpperCase()}${kind.slice(1)}, not shown here`),
    ),
  );
}

function item(node: PageElement, actions: Actions): HTMLElement {
  // Loose lists wrap the checkbox in a paragraph along with its text.
  const kids = node.c ?? [];
  const first = kids[0];
  const wrapped = typeof first === "object" && first.t === "p" ? first : null;
  const line = wrapped?.c ?? kids;
  const task = line[0];
  if (typeof task !== "object" || task.t !== "task") return el("li", {}, ...draw(kids, actions));
  const rest = line.slice(1);
  const body = wrapped ? [{ ...wrapped, c: rest }, ...kids.slice(1)] : rest;
  const label = textOf(rest).trim();
  return el("li", { class: "task" }, checkbox(task, label, actions), el("div", {}, ...draw(body, actions)));
}

function checkbox(node: PageElement, label: string, actions: Actions): HTMLInputElement {
  const box = el("input", { type: "checkbox", "aria-label": label || "Task" });
  box.checked = node.checked === true;
  const tick = node.find && node.replace !== undefined ? actions.tick : undefined;
  box.disabled = !tick;
  if (tick) box.addEventListener("change", () => tick(node, box));
  return box;
}

/** The words in nodes, without those of a list nested in them. */
function textOf(nodes: PageNode[]): string {
  return nodes
    .map((n) => (typeof n === "string" ? n : n.t === "ul" || n.t === "ol" ? "" : textOf(n.c ?? [])))
    .join("");
}

/** Lines up a column of numbers on the right unless the page says otherwise. */
function alignNumbers(table: HTMLTableElement): void {
  const rows = [...table.querySelectorAll("tr")].map((row) => [...row.children]);
  const body = rows.filter((cells) => cells.some((cell) => cell.tagName === "TD"));
  for (let col = 1; col < (rows[0]?.length ?? 0); col++) {
    const cells = body.map((row) => row[col]?.textContent?.trim() ?? "");
    if (!cells.some(Boolean) || !cells.every((text) => !text || NUMBER.test(text))) continue;
    for (const row of rows) {
      const cell = row[col];
      if (cell && !cell.className) cell.className = "to-right";
    }
  }
}

import { reader } from "../read/reader.ts";
import { backButton, el } from "../shared/dom.ts";
import type { Host } from "../shared/host.ts";
import { isPage } from "../shared/page.ts";
import { explain } from "../shared/problem.ts";
import { toast } from "../shared/states.ts";
import { isLinks, type Link, type Links } from "./data.ts";

type Side = "from" | "to";

/** One page whose links were looked at, and how that view was left. */
interface Stop {
  links: Links;
  side: Side;
  all: boolean; // every link is shown, not only the first few
  scroll: number;
}

/** How many links are shown at first: this many, or fewer if they are tall. */
const FIRST = 6;
const FEWEST = 3;
const TALLEST = 850;

const stop = (links: Links): Stop => ({
  links,
  side: links.from.length === 0 && links.to.length > 0 ? "to" : "from",
  all: false,
  scroll: 0,
});

const incomplete = (unread: number): string =>
  `${unread === 1 ? "One page" : `${unread} pages`} couldn't be read in full, so some links may be missing.`;

/** Shows what links to a page and what it links to, and goes from page to page. */
export function links(first: Links, host: Host): HTMLElement {
  const trail: Stop[] = [stop(first)];
  const scroll = el("div", { class: "scroll" });
  const note = toast();
  const card = el("article", { class: "card" }, scroll, note.node);
  const frame = el("div", {}, card);
  const { callTool } = host;
  let request = 0; // the newest load; an older answer is dropped

  const here = () => trail[trail.length - 1]!;

  async function load(path: string): Promise<Links> {
    const result = await callTool!("wiki_show_links", { path });
    if (!isLinks(result.structuredContent)) throw new Error("The wiki sent something this app can't read");
    return result.structuredContent;
  }

  /** Runs a load for something the person pressed; `done` gets the newest answer. */
  async function go<T>(waiting: string, failed: string, what: Promise<T>, done: (value: T) => void): Promise<void> {
    const turn = ++request;
    card.setAttribute("aria-busy", "true");
    note.show(waiting);
    try {
      const value = await what;
      if (turn !== request) return;
      note.clear();
      done(value);
    } catch (err) {
      if (turn === request) note.show(explain(err, failed));
    } finally {
      if (turn === request) card.removeAttribute("aria-busy");
    }
  }

  function open(path: string): void {
    here().scroll = scroll.scrollTop;
    const at = trail.findIndex((s) => s.links.path === path);
    if (at >= 0) return leave(at + 1);
    void go("Looking for links…", "The links of that page can't be shown.", load(path), (found) => {
      trail.push(stop(found));
      render("title");
    });
  }

  /** Goes back to an earlier page, dropping what is still loading. */
  function leave(keep: number): void {
    request++;
    card.removeAttribute("aria-busy");
    note.clear();
    trail.length = keep;
    render("title");
  }

  function read(): void {
    const { path, title } = here().links;
    here().scroll = scroll.scrollTop;
    const page = callTool!("wiki_show", { path }).then((result) => {
      if (!isPage(result.structuredContent)) throw new Error("The wiki sent something this app can't read");
      return result.structuredContent;
    });
    void go("Opening the page…", "This page couldn't be opened.", page, (found) => {
      const back = () => {
        frame.replaceChildren(card);
        render("read");
      };
      const view = reader(found, host, { name: `the links of ${title}`, back });
      frame.replaceChildren(view);
      view.querySelector<HTMLElement>("h2")!.focus({ preventScroll: true });
    });
  }

  /** A chat can be opened again much later, with the links as they were then. */
  async function refresh(): Promise<void> {
    const place = trail[0]!;
    try {
      const found = await load(place.links.path);
      if (JSON.stringify(found) === JSON.stringify(place.links)) return;
      place.links = found;
      if (place === here()) render();
    } catch (err) {
      console.error("reading the links again", err); // what is shown is the best there is
    }
  }

  function press(key: string, attrs: Record<string, string>, act: () => void, ...kids: (Node | string)[]): HTMLElement {
    const button = el("button", { type: "button", "data-key": key, ...attrs }, ...kids);
    button.addEventListener("click", act);
    return button;
  }

  function tab(side: Side, text: string): HTMLElement {
    const on = here().side === side;
    return press(side, { "aria-pressed": String(on) }, () => {
      Object.assign(here(), { side, all: false });
      render();
    }, text);
  }

  function row(link: Link, index: number): HTMLElement {
    const { side } = here();
    const kids: HTMLElement[] = [el("span", { class: "name" }, link.title)];
    if (!link.path) kids.push(el("span", { class: "unwritten" }, "Not written yet"));
    if (link.embed) {
      kids.push(el("span", { class: "sentence" }, side === "from" ? "Shows this page in full" : "Shown in full on this page"));
    } else if (link.words || link.before || link.after) {
      kids.push(el("span", { class: "sentence" }, link.before, link.words && el("mark", {}, link.words), link.after));
    }
    const path = link.path;
    return el(
      "li",
      {},
      path && callTool ? press(`row ${index}`, { class: "row" }, () => open(path), ...kids) : el("div", { class: "row" }, ...kids),
    );
  }

  /** Draws the current stop. The focus goes to `focus`, or stays on the same
   * button. "title" is for a new page: the button that led to it is gone. */
  function render(focus = (document.activeElement as HTMLElement | null)?.dataset?.key): void {
    const { links: page, side, all, scroll: top } = here();
    const previous = trail[trail.length - 2]?.links;
    const found = page[side];
    const rows = found.slice(0, all ? undefined : FIRST).map(row);
    const none = side === "from" ? "No other page links here." : "This page doesn't link to any other page.";
    const list = found.length ? el("ul", { class: "links" }, ...rows) : el("p", { class: "none muted" }, none);
    const more = press("more", { class: "btn" }, () => {
      here().all = true;
      here().scroll = scroll.scrollTop;
      render(`row ${list.childElementCount}`);
    });

    scroll.replaceChildren(
      ...(previous ? [el("div", { class: "way" }, backButton(previous.title, () => leave(trail.length - 1)))] : []),
      el(
        "header",
        { class: "top" },
        el(
          "div",
          {},
          el("h2", { tabindex: -1, "data-key": "title" }, page.title),
          page.description && el("p", { class: "muted" }, page.description),
        ),
        callTool && press("read", { class: "btn" }, read, "Read page"),
      ),
      el(
        "div",
        { class: "tabs", role: "group", "aria-label": "Which links to show" },
        tab("from", `Mentioned on ${page.from.length}`),
        tab("to", `Links to ${page.to.length}`),
      ),
      list,
      el("div", { class: "more" }, more),
      ...(page.unread ? [el("p", { class: "none muted" }, incomplete(page.unread))] : []),
    );
    fit();
    if (focus) scroll.querySelector<HTMLElement>(`[data-key="${focus}"]`)?.focus({ preventScroll: true });
    scroll.scrollTop = top;
  }

  /** Leaves out links until the card is short enough, and says how many are out. */
  function fit(): void {
    const list = scroll.querySelector(".links");
    const more = scroll.querySelector<HTMLElement>(".more")!;
    const total = here().links[here().side].length;
    const update = () => {
      const left = list ? total - list.childElementCount : 0;
      more.hidden = left === 0;
      more.firstElementChild!.textContent = `Show ${left} more`;
    };
    update();
    while (list && !here().all && list.childElementCount > FEWEST && scroll.scrollHeight > TALLEST) {
      list.lastElementChild!.remove();
      update();
    }
  }

  render();
  queueMicrotask(fit); // it has no height until the caller has put the card on the page
  if (callTool) void refresh();
  return frame;
}

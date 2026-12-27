import { backButton, el, icon } from "../shared/dom.ts";
import type { Host } from "../shared/host.ts";
import { day, isPage, sectionOf, type Page, type PageElement } from "../shared/page.ts";
import { explain } from "../shared/problem.ts";
import { toast } from "../shared/states.ts";
import { draw, type Actions } from "../shared/tree.ts";

/** One page the reader has been to, and how they left it. */
interface Stop {
  page: Page;
  /** The open section. Only one is, which keeps the card short; -1 is none. */
  open: number;
  scroll: number;
}

const stop = (page: Page): Stop => ({ page, open: page.sections.length ? 0 : -1, scroll: 0 });

/** Where the reader came from, when another view opened it. */
export interface Origin {
  /** "Back to" goes in front of it. */
  name: string;
  back(): void;
}

/** Shows first and lets the reader follow its links, all inside one card. */
export function reader(first: Page, host: Host, origin?: Origin): HTMLElement {
  const trail: Stop[] = [stop(first)];
  const scroll = el("div", { class: "scroll" });
  const note = toast();
  const card = el("article", { class: "card" }, scroll, note.node);
  const { callTool, openLink } = host;
  let request = 0; // the newest load; an older answer is dropped
  let saving = false;

  const here = () => trail[trail.length - 1]!;

  const actions: Actions = {
    open: callTool && ((path, hash) => void open(path, hash)),
    jump,
    missing: (name) => note.show(`Nobody has written "${name}" yet`, true),
    link:
      openLink &&
      ((url) => {
        openLink(url).catch(() => note.show("The link couldn't be opened.", true));
      }),
    tick: callTool && ((task, box) => void tick(task, box)),
  };

  async function load(path: string): Promise<Page> {
    const result = await callTool!("wiki_show", { path });
    if (!isPage(result.structuredContent)) throw new Error("The wiki sent something this app can't read");
    return result.structuredContent;
  }

  async function open(path: string, hash?: string): Promise<void> {
    const target = path.replace(/\.md$/, "");
    const at = trail.findIndex((s) => s.page.path === target);
    const turn = ++request;
    here().scroll = scroll.scrollTop;
    if (at >= 0) {
      if (at === trail.length - 1 && !hash) return note.show("You are on this page", true);
      trail.length = at + 1;
    } else {
      card.setAttribute("aria-busy", "true");
      note.show("Opening the page…");
      try {
        const page = await load(target);
        if (turn !== request) return;
        trail.push(stop(page));
      } catch (err) {
        if (turn === request) note.show(explain(err, "This page couldn't be opened."));
        return;
      } finally {
        if (turn === request) card.removeAttribute("aria-busy");
      }
    }
    render(true);
    if (hash) jump(hash);
  }

  function back(): void {
    request++;
    card.removeAttribute("aria-busy");
    trail.pop();
    render(true);
  }

  function jump(hash: string): void {
    const at = sectionOf(here().page, hash);
    if (at === null) return note.show("That part of the page isn't there", true);
    if (at >= 0 && at !== here().open) {
      here().open = at;
      render();
    }
    const target = [...scroll.querySelectorAll<HTMLElement>("[data-anchor]")].find((n) => n.dataset.anchor === hash);
    if (target) scroll.scrollTop += target.getBoundingClientRect().top - scroll.getBoundingClientRect().top - 8;
  }

  /** Saves a ticked box to the page, then shows the page as it now is. */
  async function tick(task: PageElement, box: HTMLInputElement): Promise<void> {
    const place = here();
    const on = box.checked;
    const boxes = () => [...scroll.querySelectorAll<HTMLInputElement>("input")];
    const index = boxes().indexOf(box);
    const { find, replace } = task;
    let outcome = on ? "Ticked and saved to the page" : "Unticked and saved to the page";
    let saved = true;
    saving = true;
    lock();
    note.show("Saving…");
    try {
      // The box may have been drawn a while ago. `unique` makes the server refuse
      // rather than tick another task that has the same words by now.
      await callTool!("wiki_edit", { path: place.page.path, operations: [{ find, replace, unique: true }] });
      Object.assign(task, { checked: on, find: replace, replace: find });
    } catch (err) {
      saved = false;
      outcome = `Not saved. ${explain(err, "")}`.trim();
    }
    // The page may have changed since it was opened, and every other box needs
    // an edit that fits the new text.
    try {
      const page = await load(place.page.path);
      if (!saved && JSON.stringify(page) !== JSON.stringify(place.page)) {
        outcome = "Not saved. The page had changed, and this is how it is now.";
      }
      place.page = page;
    } catch (err) {
      console.error("reloading after a save", err); // what is shown is still right
    }
    saving = false;
    if (place === here()) {
      const stayed = box.isConnected;
      place.scroll = scroll.scrollTop;
      render();
      if (stayed) boxes()[index]?.focus({ preventScroll: true });
    } else {
      lock();
    }
    note.show(outcome, saved);
  }

  /** Turns every box off during a save, wherever the reader goes meanwhile, and
   * back on after it. Two saves at once could undo each other. */
  function lock(): void {
    for (const box of scroll.querySelectorAll<HTMLInputElement>("input")) {
      if (box.disabled && !box.hasAttribute("data-locked")) continue; // never tickable
      box.disabled = saving;
      box.toggleAttribute("data-locked", saving);
    }
  }

  function toggle(index: number): void {
    const button = () => scroll.querySelectorAll<HTMLElement>(".fold > h3 > button")[index]!;
    const before = button().getBoundingClientRect().top;
    here().open = here().open === index ? -1 : index;
    here().scroll = scroll.scrollTop;
    render();
    // Keep the pressed title where it was, then bring what it opened into view.
    const now = button();
    now.focus({ preventScroll: true });
    scroll.scrollTop += now.getBoundingClientRect().top - before;
    const frame = scroll.getBoundingClientRect();
    const hidden = now.closest(".fold")!.getBoundingClientRect().bottom - frame.bottom;
    if (here().open === index && hidden > 0) {
      scroll.scrollTop += Math.min(hidden, now.getBoundingClientRect().top - frame.top);
    }
  }

  /** Draws the current stop. A new page also takes the focus, for a keyboard or
   * screen reader that was on the link now gone. */
  function render(arrived = false): void {
    const { page, open: shown, scroll: top } = here();
    const previous = trail[trail.length - 2]?.page;
    note.clear();

    const head = el("header", { class: "head" });
    if (previous) head.append(backButton(previous.title, back));
    else if (origin) head.append(backButton(origin.name, origin.back));
    const title = el("h2", { tabindex: -1 }, page.title);
    head.append(title);

    const empty = page.intro.length === 0 && page.sections.length === 0;
    scroll.replaceChildren(
      head,
      el("div", { class: "prose" }, ...(empty ? [el("p", { class: "muted" }, "This page is empty.")] : draw(page.intro, actions))),
      ...page.sections.map((section, i) => {
        const on = i === shown;
        const button = el("button", { type: "button", "aria-expanded": String(on) }, section.title || "Untitled", icon("M6 3l5 5-5 5"));
        button.addEventListener("click", () => toggle(i));
        return el(
          "section",
          { class: on ? "fold open" : "fold", "data-anchor": section.id },
          el("h3", {}, button),
          on && el("div", { class: "prose" }, ...draw(section.nodes, actions)),
        );
      }),
      el(
        "footer",
        { class: "tail muted" },
        page.truncated && el("p", {}, "This page is very long. The end of it is not shown here."),
        el("p", {}, page.date ? `${page.path}, written ${day(page.date)}` : page.path),
      ),
    );
    if (saving) lock();
    if (arrived) title.focus({ preventScroll: true });
    scroll.scrollTop = top;
  }

  render();
  return card;
}

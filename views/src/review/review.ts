import { el } from "../shared/dom.ts";
import type { Host } from "../shared/host.ts";
import { explain } from "../shared/problem.ts";
import { draw } from "../shared/tree.ts";
import { label, operations, receiptOf, type Edits } from "./edits.ts";

const CHANGED = "The page has changed since this edit, so it can't be undone here.";

/** Shows what an edit changed, one change at a time, and undoes any of it. */
export function review(edits: Edits, host: Host, args: Record<string, unknown>): HTMLElement {
  const { callTool } = host;
  const { changes } = edits;
  let at = 0;
  let undone = changes.map(() => false);
  let receipt: string | null = edits.receipt;
  let asking = false; // whether to undo everything
  let expanded = false;
  let busy = "";
  let problem = "";
  let stale = false;

  const scroll = el("div", { class: "scroll" });
  const card = el("article", { class: "card" }, scroll);

  /** Changes the page on the wiki so that these changes are undone and no others. */
  async function save(next: boolean[], doing: string): Promise<void> {
    const focus = asking ? "all" : focused();
    asking = false;
    problem = "";
    busy = doing;
    render();
    try {
      // The receipt makes the server refuse if the page changed in any way since.
      const result = await callTool!("wiki_edit", {
        path: edits.path,
        operations: operations(edits, undone, next),
        unchanged_since: receipt,
      });
      undone = next;
      receipt = receiptOf(result);
      if (!receipt) {
        stale = true;
        problem = "To change more, ask to see the edit again.";
      }
    } catch (err) {
      const why = explain(err, "");
      stale = why === explain("the page has changed since this edit", "");
      problem = stale ? CHANGED : why ? `Nothing was changed. ${why}` : "That didn't finish. Try again.";
    }
    busy = "";
    render(focus);
  }

  /** A chat can be opened again much later, with the result it had then. */
  async function check(): Promise<void> {
    try {
      await callTool!("wiki_show_edits", args);
    } catch (err) {
      if (receipt !== edits.receipt || busy) return; // this app changed the page itself
      if (explain(err, "") === "") return; // no answer says nothing about the page
      stale = true;
      asking = false;
      problem = CHANGED;
      render();
    }
  }

  function button(key: string, text: string, act: () => void, options: { off?: boolean; main?: boolean; name?: string } = {}) {
    const node = el(
      "button",
      { type: "button", class: options.main ? "btn main" : "btn", "data-key": key, disabled: options.off, "aria-label": options.name },
      text,
    );
    node.addEventListener("click", act);
    return node;
  }

  function go(step: number): void {
    at += step;
    expanded = false;
    problem = stale ? CHANGED : "";
    // At either end the arrow just used is off, so the focus goes to the other one.
    render(at === 0 ? "next" : at === changes.length - 1 ? "back" : focused());
  }

  /** The button that has the focus. */
  function focused(): string | undefined {
    return (document.activeElement as HTMLElement | null)?.dataset?.key;
  }

  function status(): string {
    const count = undone.filter(Boolean).length;
    if (busy) return busy;
    if (count === changes.length) return count === 1 ? "Undone" : "All changes undone";
    const saved = changes.length - count;
    if (count > 0) return `${saved} saved, ${count} undone`;
    return saved === 1 ? "1 change saved" : `${saved} changes saved`;
  }

  function controls(): HTMLElement {
    const many = changes.length > 1;
    const off = busy !== "" || stale;
    const isUndone = undone[at]!;
    if (asking) {
      const left = undone.filter((u) => !u).length;
      return el(
        "div",
        { class: "bar ask" },
        el("p", {}, `Undo ${left === 1 ? "the change that is left" : `all ${left} changes`}? The page goes back to how it was before, for everyone who uses it.`),
        el(
          "div",
          { class: "row" },
          button("undo-all", "Undo all", () => void save(changes.map(() => true), "Undoing…"), { main: true }),
          button("keep", "Keep the changes", () => {
            asking = false;
            render("all");
          }),
        ),
      );
    }
    return el(
      "div",
      { class: "bar" },
      many && button("back", "‹", () => go(-1), { off: at === 0, name: "Previous change" }),
      many && el("span", { class: "muted count" }, `${at + 1} of ${changes.length}`),
      many && button("next", "›", () => go(1), { off: at === changes.length - 1, name: "Next change" }),
      callTool &&
        button(
          "one",
          isUndone ? "Redo change" : "Undo change",
          () => void save(undone.map((u, i) => (i === at ? !u : u)), isUndone ? "Redoing…" : "Undoing…"),
          { off },
        ),
    );
  }

  /** Draws everything. The focus stays on the same button, or goes to `focus`. */
  function render(focus = focused()): void {
    const change = changes[at]!;
    const isUndone = undone[at]!;
    const all = undone.every(Boolean);
    const text = label(change);
    const shown = el("div", { class: "prose" }, ...draw(change.nodes, {}));
    const more = button("more", "Show all of this change", () => {
      expanded = true;
      render();
    });
    const body = el(
      "section",
      { class: isUndone ? "change undone" : "change" },
      el("p", { class: "muted", "aria-live": "polite" }, isUndone ? `Undone: ${text[0]!.toLowerCase()}${text.slice(1)}` : text),
      shown,
      more,
    );
    scroll.replaceChildren(
      el(
        "header",
        { class: "top" },
        el("div", {}, el("h2", {}, edits.title), el("p", { class: "muted", role: "status" }, status())),
        callTool &&
          changes.length > 1 &&
          button(
            "all",
            all ? "Redo all" : "Undo all",
            () => {
              if (all) return void save(changes.map(() => false), "Redoing…");
              asking = true;
              render("undo-all");
            },
            { off: busy !== "" || stale || asking },
          ),
      ),
      controls(),
      ...(problem ? [el("p", { class: "problem", role: "alert" }, problem)] : []),
      body,
    );
    more.hidden = true;
    cut();
    if (focus) scroll.querySelector<HTMLElement>(`[data-key="${focus}"]:not(:disabled)`)?.focus({ preventScroll: true });
  }

  /** Cuts a long change short, so that the card stays a card. */
  function cut(): void {
    const shown = scroll.querySelector(".change .prose")!;
    if (expanded || shown.scrollHeight <= 520) return;
    shown.classList.add("cut");
    scroll.querySelector<HTMLElement>("[data-key=more]")!.hidden = false;
  }

  render();
  queueMicrotask(cut); // it has no height until the caller has put the card on the page
  if (callTool && Array.isArray(args.edits)) void check();
  return card;
}

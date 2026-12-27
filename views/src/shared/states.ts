import { el } from "./dom.ts";

/** A card with only a message: loading, an error, or nothing to show. */
export function stateCard(title: string, detail = "", kind: "status" | "alert" = "status"): HTMLElement {
  return el(
    "div",
    { class: "card state", role: kind },
    el("p", { class: "state-title" }, title),
    detail && el("p", { class: "muted" }, detail),
  );
}

/** A short message over the bottom of a card, so the card keeps its height. */
export interface Toast {
  node: HTMLElement;
  /** Shows text until `clear`, or for a few seconds when `brief`. */
  show(text: string, brief?: boolean): void;
  clear(): void;
}

export function toast(): Toast {
  const node = el("div", { class: "toast", role: "status" });
  let timer: ReturnType<typeof setTimeout> | undefined;
  const clear = () => {
    clearTimeout(timer);
    node.textContent = "";
  };
  return {
    node,
    clear,
    show(text, brief = false) {
      clear();
      node.textContent = text;
      if (brief) timer = setTimeout(clear, 5000);
    },
  };
}

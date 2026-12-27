import { el } from "./dom.ts";
import { connect, type Host } from "./host.ts";
import { explain } from "./problem.ts";
import { textOf } from "./result.ts";
import { stateCard } from "./states.ts";
import "./base.css";
import "./prose.css";

export interface View<T> {
  name: string;
  /** Shown while the tool runs. */
  loading: string;
  /** Shown when the tool fails for a reason explain() doesn't know. */
  failed: string;
  accepts(data: unknown): data is T;
  /** Draws the result. args are what the tool was called with. */
  draw(data: T, host: Host, args: Record<string, unknown>): HTMLElement;
}

/** Runs an app: loading, then its result, or why there is none. */
export function start<T>(view: View<T>): void {
  const root = document.getElementById("root")!;
  const show = (card: HTMLElement) => root.replaceChildren(card);
  let args: Record<string, unknown> = {};

  show(stateCard(view.loading));
  void connect(`my-wiki ${view.name}`, {
    input(given) {
      args = given;
    },
    result(result, host) {
      const text = textOf(result);
      if (result.isError) {
        show(stateCard(explain(text, view.failed), "alert"));
      } else if (view.accepts(result.structuredContent)) {
        show(view.draw(result.structuredContent, host, args));
      } else if (text) {
        // A client or gateway that drops the structured part still has the text.
        show(el("div", { class: "card" }, el("pre", { class: "scroll source" }, text)));
      } else {
        show(stateCard(view.failed, "alert"));
      }
    },
    stopped(message) {
      show(stateCard(message));
    },
  });
}

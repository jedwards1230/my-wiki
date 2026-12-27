import { el } from "../shared/dom.ts";
import { connect } from "../shared/host.ts";
import { textOf } from "../shared/result.ts";
import { stateCard } from "../shared/states.ts";
import { isPage } from "./page.ts";
import { reader } from "./reader.ts";
import "../shared/base.css";
import "./read.css";

const root = document.getElementById("root")!;
const show = (card: HTMLElement) => root.replaceChildren(card);

show(stateCard("Opening the page…"));

void connect("my-wiki read", {
  input(args) {
    if (typeof args.path === "string") show(stateCard(`Opening ${args.path}…`));
  },
  result(result, host) {
    const text = textOf(result);
    if (result.isError) {
      show(stateCard("Couldn't open this page", text, "alert"));
    } else if (isPage(result.structuredContent)) {
      show(reader(result.structuredContent, host));
    } else if (text) {
      // A client or gateway that drops the structured part still has the source.
      show(el("div", { class: "card" }, el("pre", { class: "scroll source" }, text)));
    } else {
      show(stateCard("Nothing to show", "The wiki answered without a page."));
    }
  },
  cancelled(reason) {
    show(stateCard("The page was not opened", reason));
  },
  failed(message) {
    show(stateCard("Couldn't connect to the chat", message, "alert"));
  },
});

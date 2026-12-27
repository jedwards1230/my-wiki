import assert from "node:assert/strict";
import { test } from "node:test";
import { setImmediate as settle } from "node:timers/promises";
import type { Host } from "../shared/host.ts";
import type { ToolResult } from "../shared/result.ts";
import { useDom } from "../shared/testdom.ts";
import type { Edits } from "./edits.ts";
import { review } from "./review.ts";

useDom();

const EDITS: Edits = {
  path: "network/nas",
  title: "NAS",
  receipt: "r0",
  same: ["It holds ", ".\nIt takes ", ".\n"],
  changes: [
    { kind: "changed", nodes: [{ t: "p", c: ["It holds ", { t: "was", c: ["8"] }, { t: "now", c: ["16"] }] }], before: "8", after: "16" },
    { kind: "changed", nodes: ["two"], before: "an hour", after: "a day" },
  ],
};
const ARGS = { path: "network/nas", edits: [{ receipt: "r0" }] };

type Call = { name: string; args: Record<string, any> };

/** A wiki that records edits; `fail` makes the next call of a tool fail. */
function wiki() {
  const calls: Call[] = [];
  const fail = new Map<string, string>();
  const host: Host = {
    async callTool(name, args): Promise<ToolResult> {
      calls.push({ name, args });
      const error = fail.get(name);
      fail.delete(name);
      if (error !== undefined) throw new Error(error);
      return { content: [{ type: "text", text: "the page" }, { type: "text", text: `Receipt: r${calls.length}\n` }] };
    },
  };
  return { host, fail, saves: () => calls.filter((c) => c.name === "wiki_edit").map((c) => c.args) };
}

function open(host: Host, args: Record<string, unknown> = {}) {
  const card = review(EDITS, host, args);
  document.body.replaceChildren(card);
  const button = (key: string) => card.querySelector<HTMLButtonElement>(`[data-key="${key}"]`);
  return {
    card,
    button,
    async press(key: string) {
      const node = button(key);
      assert.ok(node && !node.disabled, `${key} can be pressed`);
      node.click();
      await settle();
    },
    status: () => card.querySelector("[role=status]")!.textContent,
    problem: () => card.querySelector(".problem")?.textContent ?? "",
  };
}

test("undo sends one small edit, tied to the page as it was left", async () => {
  const { host, saves } = wiki();
  const app = open(host);
  assert.equal(app.status(), "2 changes saved");
  assert.equal(app.card.querySelector("del.was")!.textContent, "8");
  await app.press("one");
  assert.deepEqual(saves()[0], {
    path: "network/nas",
    operations: [{ find: "It holds 16.\n", replace: "It holds 8.\n", unique: true }],
    unchanged_since: "r0",
  });
  assert.equal(app.status(), "1 saved, 1 undone");
  assert.equal(app.button("one")!.textContent, "Redo change");

  await app.press("one");
  assert.equal(saves()[1]!.unchanged_since, "r1", "the next edit builds on the last one");
  assert.equal(saves()[1]!.operations[0].replace, "It holds 16.\n");
  assert.equal(app.status(), "2 changes saved");
});

test("undo all asks first, and only then writes", async () => {
  const { host, saves } = wiki();
  const app = open(host);
  await app.press("all");
  assert.equal(saves().length, 0);
  await app.press("keep");
  assert.equal(saves().length, 0);
  await app.press("all");
  await app.press("undo-all");
  assert.equal(saves()[0]!.operations.length, 2);
  assert.equal(app.status(), "All changes undone");
  assert.equal(app.button("all")!.textContent, "Redo all");
});

test("a page that changed since is left alone, and nothing more is offered", async () => {
  const { host, fail } = wiki();
  const app = open(host);
  fail.set("wiki_edit", "the page has changed since this edit");
  await app.press("one");
  assert.equal(app.status(), "2 changes saved");
  assert.equal(app.problem(), "The page has changed since this edit, so it can't be undone here.");
  assert.ok(app.button("one")!.disabled && app.button("all")!.disabled);
});

test("another failure can be tried again and doesn't show the server's words", async () => {
  const { host, fail } = wiki();
  const app = open(host);
  fail.set("wiki_edit", "request timed out");
  await app.press("one");
  assert.equal(app.problem(), "That didn't finish. Try again.");
  await app.press("one");
  assert.equal(app.problem(), "");
  assert.equal(app.status(), "1 saved, 1 undone");
});

test("opening an old chat checks whether the page is still the same", async () => {
  const { host, fail } = wiki();
  fail.set("wiki_show_edits", "the page has changed since this edit");
  const app = open(host, ARGS);
  await settle();
  assert.ok(app.button("one")!.disabled);
  assert.match(app.problem(), /has changed since/);

  fail.set("wiki_show_edits", "network down");
  const other = open(host, ARGS);
  await settle();
  assert.ok(!other.button("one")!.disabled, "no answer says nothing about the page");
});

test("nothing can be pressed twice while a change is being saved", () => {
  const app = open({ callTool: () => new Promise(() => {}) });
  app.button("one")!.click();
  assert.equal(app.status(), "Undoing…");
  assert.ok(app.button("one")!.disabled && app.button("all")!.disabled);
});

test("without tool calls the changes can only be read", () => {
  const app = open({});
  assert.ok(!app.button("one") && !app.button("all"));
  app.button("next")!.click();
  assert.equal(app.card.querySelector(".prose")!.textContent, "two");
  assert.ok(app.button("next")!.disabled);
});

test("the focus stays where a keyboard left it", async () => {
  const app = open(wiki().host);
  const on = () => (document.activeElement as HTMLElement).dataset.key;
  app.button("one")!.focus();
  await app.press("one");
  assert.equal(on(), "one", "after a save, which turns the button off for a moment");
  app.button("next")!.focus();
  await app.press("next");
  assert.equal(on(), "back", "at the last change, where next is off");
});

test("a long change is cut short from the start, until all of it is asked for", async (t) => {
  // happy-dom has no layout: like in a browser, only what is on the page has a height.
  const proto = document.defaultView!.HTMLElement.prototype as { scrollHeight?: number };
  Object.defineProperty(proto, "scrollHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.isConnected ? 900 : 0;
    },
  });
  t.after(() => delete proto.scrollHeight);
  const app = open(wiki().host);
  await settle();
  assert.equal(app.button("more")!.hidden, false);
  assert.ok(app.card.querySelector(".prose.cut"));
  await app.press("more");
  assert.equal(app.button("more")!.hidden, true);
  assert.equal(app.card.querySelector(".prose.cut"), null);
});

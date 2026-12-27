import assert from "node:assert/strict";
import { test } from "node:test";
import { setImmediate as settle } from "node:timers/promises";
import type { Host } from "../shared/host.ts";
import { useDom } from "../shared/testdom.ts";
import type { Page, PageNode } from "../shared/page.ts";
import { reader as build } from "./reader.ts";

useDom();

function reader(first: Page, host: Host): HTMLElement {
  const card = build(first, host);
  document.body.replaceChildren(card); // a checkbox off the page sends no events
  return card;
}

const link = (page: string): PageNode => ({ t: "a", page, c: [page] });
const page = (path: string, ...intro: PageNode[]): Page => ({ path, title: path.toUpperCase(), intro, sections: [] });
const title = (card: HTMLElement) => card.querySelector("h2")!.textContent;
const toast = (card: HTMLElement) => card.querySelector(".toast")!.textContent;
const follow = (card: HTMLElement, to: string) =>
  [...card.querySelectorAll<HTMLElement>("[role=link]")].find((a) => a.textContent === to)!.click();

/** A wiki whose answers wait until the test lets them through. */
function wiki(pages: Page[]) {
  const waiting = new Map<string, () => void>();
  const host: Host = {
    callTool: (_, { path }) =>
      new Promise((resolve, reject) => {
        const found = pages.find((p) => p.path === path);
        waiting.set(String(path), () => (found ? resolve({ structuredContent: found }) : reject(new Error("not found"))));
      }),
  };
  const answer = async (path: string) => {
    waiting.get(path)!();
    await settle();
  };
  return { host, answer };
}

test("a link opens in place, and back returns", async () => {
  const { host, answer } = wiki([page("b", link("a"))]);
  const card = reader(page("a", link("b")), host);
  assert.ok(!card.querySelector(".back"));
  follow(card, "b");
  assert.equal(title(card), "A", "the page stays while the next one loads");
  await answer("b");
  assert.equal(title(card), "B");
  assert.equal(card.querySelector(".back")!.textContent, "‹ Back to A");
  follow(card, "a"); // already behind us, so this goes back instead of on
  assert.equal(title(card), "A");
  assert.ok(!card.querySelector(".back"));
});

test("the last link pressed wins, whatever order the answers come in", async () => {
  const { host, answer } = wiki([page("b"), page("c")]);
  const card = reader(page("a", link("b"), link("c")), host);
  follow(card, "b");
  follow(card, "c");
  await answer("c");
  await answer("b");
  assert.equal(title(card), "C");
  assert.equal(card.hasAttribute("aria-busy"), false);
});

test("a page that won't open leaves the reader where they were", async () => {
  const { host, answer } = wiki([]);
  const card = reader(page("a", link("b")), host);
  follow(card, "b");
  await answer("b");
  assert.equal(title(card), "A");
  assert.equal(toast(card), "This page couldn't be opened.");
  assert.equal(card.hasAttribute("aria-busy"), false);
});

const task = (checked: boolean): PageNode => ({ t: "ul", c: [{ t: "li", c: [{ t: "task", checked, find: "[ ] x", replace: "[x] x" }, "x"] }] });

test("ticking a box saves it and shows the page as saved", async () => {
  const calls: unknown[] = [];
  const card = reader(page("a", task(false)), {
    async callTool(name, args) {
      calls.push([name, args]);
      return { structuredContent: page("a", task(true)) };
    },
  });
  card.querySelector("input")!.click();
  await settle();
  assert.deepEqual(calls, [
    ["wiki_edit", { path: "a", operations: [{ find: "[ ] x", replace: "[x] x", unique: true }] }],
    ["wiki_show", { path: "a" }],
  ]);
  assert.equal(card.querySelector("input")!.checked, true);
  assert.equal(toast(card), "Ticked and saved to the page");
});

test("a box that couldn't be saved goes back to how it was", async () => {
  const card = reader(page("a", task(false)), { callTool: () => Promise.reject(new Error("declined")) });
  const box = card.querySelector("input")!;
  box.click();
  await settle();
  assert.equal(card.querySelector("input")!.checked, false);
  assert.equal(card.querySelector("input")!.disabled, false);
  assert.equal(toast(card), "Not saved.");
});

test("without tool calls the page is still readable", () => {
  const card = reader(page("a", link("b"), task(true)), {});
  assert.ok(!card.querySelector("[role=link]"));
  assert.equal(card.querySelector("input")!.disabled, true);
});

test("one section is open at a time", () => {
  const card = reader({ ...page("a"), sections: ["One", "Two"].map((t) => ({ title: t, nodes: [t] })) }, {});
  const open = () => [...card.querySelectorAll(".fold.open")].map((s) => s.querySelector("button")!.textContent);
  const press = (i: number) => card.querySelectorAll<HTMLElement>(".fold button")[i]!.click();
  assert.deepEqual(open(), ["One"]);
  press(1);
  assert.deepEqual(open(), ["Two"]);
  press(1);
  assert.deepEqual(open(), []);
});

test("no second save can start while one is running", async () => {
  let finish = () => {};
  const saves: unknown[] = [];
  const first: Page = { ...page("a", link("b"), task(false)), sections: [{ title: "More", nodes: [task(false)] }] };
  const card = reader(first, {
    async callTool(name, args) {
      if (args.path === "b") return { structuredContent: page("b", link("a"), task(false)) };
      if (name === "wiki_show") return { structuredContent: first };
      saves.push(args);
      await new Promise<void>((resolve) => (finish = resolve));
      return {};
    },
  });
  const boxes = () => [...card.querySelectorAll("input")];
  const states = () => boxes().map((b) => b.disabled);

  boxes()[0]!.click();
  assert.deepEqual(states(), [true, true]);
  card.querySelector<HTMLElement>(".fold button")!.click(); // draws the page again
  assert.deepEqual(states(), [true]);
  follow(card, "b");
  await settle();
  assert.deepEqual(states(), [true], "another page is locked too");
  boxes()[0]!.click();
  assert.equal(saves.length, 1);

  finish();
  await settle();
  assert.equal(title(card), "B", "finishing a save doesn't move the reader");
  assert.deepEqual(states(), [false]);
});

test("a saved box stays ticked when the page can't be loaded again", async () => {
  const saves: unknown[] = [];
  const card = reader(page("a", task(false)), {
    async callTool(name, args) {
      if (name === "wiki_show") throw new Error("offline");
      saves.push((args.operations as unknown[])[0]);
      return {};
    },
  });
  const box = () => card.querySelector("input")!;
  box().click();
  await settle();
  assert.equal(box().checked, true);
  box().click();
  await settle();
  assert.equal(box().checked, false);
  assert.deepEqual(saves[1], { find: "[x] x", replace: "[ ] x", unique: true });
});

test("a box on a page that changed meanwhile shows the page as it is now", async () => {
  const card = reader(page("a", task(false)), {
    async callTool(name) {
      if (name === "wiki_edit") throw new Error("find string not found");
      return { structuredContent: page("a", "New text") };
    },
  });
  card.querySelector("input")!.click();
  await settle();
  assert.equal(card.querySelector(".prose")!.textContent, "New text");
  assert.match(toast(card)!, /^Not saved. The page had changed/);
});

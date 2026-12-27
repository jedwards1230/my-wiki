import assert from "node:assert/strict";
import { test, type TestContext } from "node:test";
import { setImmediate as settle } from "node:timers/promises";
import type { Host } from "../shared/host.ts";
import { useDom } from "../shared/testdom.ts";
import type { Link, Links } from "./data.ts";
import { links as build } from "./links.ts";

useDom();

const link = (path: string, more: Partial<Link> = {}): Link => ({ path, title: path.toUpperCase(), before: "To the ", words: path, after: ".", ...more });
const page = (path: string, from: Link[] = [], to: Link[] = []): Links => ({ path, title: path.toUpperCase(), from, to });

/** A wiki whose answers wait until the test lets them through. */
function wiki() {
  const waiting: { name: string; path: string; answer(value: unknown): Promise<void>; fail(text: string): Promise<void> }[] = [];
  const host: Host = {
    callTool: (name, args) =>
      new Promise((resolve, reject) => {
        waiting.push({
          name,
          path: String(args.path),
          answer: async (value) => (resolve({ structuredContent: value } as never), void (await settle())),
          fail: async (text) => (reject(new Error(text)), void (await settle())),
        });
      }),
  };
  return { host, waiting };
}

function open(first: Links, host: Host) {
  const frame = build(first, host);
  document.body.replaceChildren(frame);
  const all = (selector: string) => [...frame.querySelectorAll<HTMLElement>(selector)];
  return {
    frame,
    all,
    press: (key: string) => all(`[data-key="${key}"]`)[0]!.click(),
    back: () => all(".back")[0]!.click(),
    title: () => all("h2")[0]!.textContent,
    names: () => all(".name").map((n) => n.textContent),
    toast: () => all(".toast")[0]!.textContent,
    on: () => (document.activeElement as HTMLElement).dataset.key,
  };
}

test("shows both sides, with the sentence and the link marked in it", () => {
  const app = open(page("nas", [link("router")], [link("backups"), { title: "battery", words: "battery" }]), wiki().host);
  assert.deepEqual(app.all(".tabs button").map((b) => b.textContent), ["Mentioned on 1", "Links to 2"]);
  assert.deepEqual(app.names(), ["ROUTER"]);
  assert.equal(app.all(".sentence")[0]!.textContent, "To the router.");
  assert.equal(app.all(".sentence mark")[0]!.textContent, "router");
  app.press("to");
  assert.deepEqual(app.names(), ["BACKUPS", "battery"]);
  assert.deepEqual(app.all(".row").map((r) => r.tagName), ["BUTTON", "DIV"], "nobody has written the second page");
  assert.equal(app.all(".unwritten")[0]!.textContent, "Not written yet");
  assert.equal(app.on(), undefined);
});

test("starts on the side that has something, and says when neither has", () => {
  assert.deepEqual(open(page("a", [], [link("b")]), wiki().host).names(), ["B"]);
  const app = open(page("a"), wiki().host);
  assert.equal(app.all(".none")[0]!.textContent, "No other page links here.");
  app.press("to");
  assert.equal(app.all(".none")[0]!.textContent, "This page doesn't link to any other page.");
});

test("says when pages couldn't be read", () => {
  const text = (unread?: number) => open({ ...page("a", [link("b")]), unread }, wiki().host).frame.textContent!;
  assert.ok(!/missing/.test(text()));
  assert.match(text(1), /One page couldn't be read in full, so some links may be missing\./);
  assert.match(text(3), /3 pages couldn't/);
});

test("a page opens its links in place, and back returns to the same side", async () => {
  const { host, waiting } = wiki();
  const app = open(page("a", [link("x")], [link("b")]), host);
  app.press("to");
  app.press("row 0");
  assert.equal(app.title(), "A", "the page stays while the next one loads");
  await waiting[1]!.answer(page("b", [link("a")]));
  assert.equal(app.title(), "B");
  assert.equal(app.on(), "title");
  assert.equal(app.all(".back")[0]!.textContent, "‹ Back to A");
  app.press("row 0"); // already behind us, so this goes back instead of on
  assert.equal(waiting.length, 2);
  assert.equal(app.title(), "A");
  assert.deepEqual(app.names(), ["B"]);
  assert.equal(app.all(".back").length, 0);
});

test("the last page pressed wins, and back drops one still loading", async () => {
  const { host, waiting } = wiki();
  const app = open(page("a", [link("b"), link("c")]), host);
  app.press("row 0");
  app.press("row 1");
  await waiting[2]!.answer(page("c", [link("d")]));
  await waiting[1]!.answer(page("b"));
  assert.equal(app.title(), "C");
  app.press("row 0");
  app.back();
  await waiting[3]!.answer(page("d"));
  assert.equal(app.title(), "A");
  assert.equal(app.toast(), "");
});

test("a page that is gone gives one plain sentence", async () => {
  const { host, waiting } = wiki();
  const app = open(page("a", [link("b")]), host);
  app.press("row 0");
  await waiting[1]!.fail("page not found: b.md");
  assert.equal(app.toast(), "There is no such page in the wiki.");
  assert.equal(app.title(), "A");
  assert.equal(app.all("[aria-busy]").length, 0);
});

test("Read page opens the reader in the same card, and back returns", async () => {
  const { host, waiting } = wiki();
  const app = open(page("a", [], [link("b"), link("c")]), host);
  app.press("read");
  assert.equal(waiting[1]!.name, "wiki_show");
  await waiting[1]!.answer({ path: "a", title: "A", intro: ["Hello"], sections: [] });
  assert.match(app.frame.textContent!, /Hello/);
  assert.equal(app.all(".card").length, 1);
  app.back();
  assert.deepEqual(app.names(), ["B", "C"]);
  assert.equal(app.on(), "read");
});

test("opening an old chat quietly shows the links as they are now", async () => {
  const { host, waiting } = wiki();
  const app = open(page("a", [link("b")]), host);
  assert.deepEqual([waiting[0]!.name, waiting[0]!.path], ["wiki_show_links", "a"]);
  await waiting[0]!.answer(page("a", [link("b"), link("c")]));
  assert.deepEqual(app.names(), ["B", "C"]);
  assert.equal(app.toast(), "");
});

test("without tools there is nothing to press but the two sides", () => {
  const app = open(page("a", [link("b")]), {});
  assert.deepEqual(app.all("button:not([data-key=more])").map((b) => b.dataset.key), ["from", "to"]);
});

/** happy-dom has no layout: gives a card on the page a height by its rows. */
function rowsAre(t: TestContext, height: number) {
  const proto = document.defaultView!.HTMLElement.prototype as { scrollHeight?: number };
  Object.defineProperty(proto, "scrollHeight", {
    configurable: true,
    get(this: HTMLElement) {
      return this.isConnected ? 150 + height * this.querySelectorAll(".row").length : 0;
    },
  });
  t.after(() => delete proto.scrollHeight);
}

test("a long list is cut short from the start, by what fits", async (t) => {
  const many = Array.from({ length: 9 }, (_, i) => link(`p${i}`));
  rowsAre(t, 150);
  const app = open(page("a", many), wiki().host);
  await settle();
  const more = () => app.all("[data-key=more]")[0]!;
  assert.equal(app.names().length, 4);
  assert.equal(more().textContent, "Show 5 more");
  app.press("more");
  assert.equal(app.names().length, 9);
  assert.equal(more().parentElement!.hidden, true);
  assert.equal(app.on(), "row 4", "the first of the new ones");
  app.press("to");
  app.press("from");
  assert.equal(app.names().length, 4);
});

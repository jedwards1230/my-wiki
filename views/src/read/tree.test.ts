import assert from "node:assert/strict";
import { test } from "node:test";
import { useDom } from "../shared/testdom.ts";
import type { PageNode } from "./page.ts";
import { draw, type Actions } from "./tree.ts";

useDom();

const none: Actions = { jump() {}, missing() {} };

function render(nodes: PageNode[], actions: Partial<Actions> = {}): HTMLElement {
  const root = document.createElement("div");
  root.append(...(draw(nodes, { ...none, ...actions }) as Node[]));
  return root;
}

const click = (root: HTMLElement, selector: string) => root.querySelector<HTMLElement>(selector)!.click();

test("text is never read as HTML", () => {
  const root = render([{ t: "p", c: ["<img src=x onerror=alert(1)>"] }]);
  assert.equal(root.querySelector("img"), null);
  assert.equal(root.textContent, "<img src=x onerror=alert(1)>");
});

test("an element that isn't on the list leaves only its words", () => {
  const nodes = ["script", "iframe", "img", "style", "form", "button", "P", "constructor"].map((t) => ({ t, c: [t] }));
  const root = render(nodes);
  assert.equal(root.children.length, 0);
  assert.equal(root.textContent, nodes.map((n) => n.t).join(""));
});

test("only web and mail addresses can be followed, and none is an href", () => {
  const opened: string[] = [];
  const link = (url: string) => void opened.push(url);
  for (const href of ["javascript:alert(1)", "data:text/html,x", "//x.example", "vbscript:x", " https://x.example"]) {
    const root = render([{ t: "a", href, c: ["x"] }], { link });
    assert.equal(root.querySelector("[role=link]"), null, href);
    assert.equal(root.textContent, "x");
  }
  for (const href of ["https://x.example/a", "HTTP://x.example", "mailto:a@x.example"]) {
    const root = render([{ t: "a", href, c: ["x"] }], { link });
    assert.equal(root.querySelector("[href]"), null);
    click(root, "[role=link]");
    assert.equal(opened.pop(), href);
  }
});

test("a link is plain text when the client can't follow it", () => {
  const root = render([
    { t: "a", href: "https://x.example", c: ["out"] },
    { t: "a", page: "network/nas", c: ["in"] },
  ]);
  assert.equal(root.querySelector("[role=link]"), null);
  assert.equal(root.textContent, "outin");
});

test("page links open, unwritten ones say so", () => {
  const calls: unknown[] = [];
  const root = render(
    [
      { t: "a", page: "network/nas", hash: "disks", c: ["NAS"] },
      { t: "a", missing: true, c: ["shed"] },
    ],
    { open: (page, hash) => void calls.push([page, hash]), missing: (name) => void calls.push(name) },
  );
  click(root, ".wl");
  click(root, ".gone");
  assert.deepEqual(calls, [["network/nas", "disks"], "shed"]);
});

test("an image becomes a box with its file name", () => {
  const root = render([{ t: "file", kind: "image", name: "rack.jpg", c: ["The rack"] }]);
  assert.equal(root.querySelector("img"), null);
  assert.match(root.textContent!, /rack\.jpg.*The rack.*Image, not shown here/);
});

test("a task can be ticked only with an edit to save it", () => {
  const task = (edit: object) => [{ t: "ul", c: [{ t: "li", c: [{ t: "task", ...edit }, " Swap disk", { t: "ul", c: [] }] }] }];
  const edit = { find: "[ ] Swap", replace: "[x] Swap" };
  const box = (root: HTMLElement) => root.querySelector("input")!;

  const ready = render(task(edit), { tick() {} });
  assert.equal(box(ready).hasAttribute("disabled"), false);
  assert.equal(box(ready).getAttribute("aria-label"), "Swap disk");
  assert.equal(ready.querySelector("ul")!.className, "tasks");
  assert.equal(box(render(task({}), { tick() {} })).hasAttribute("disabled"), true);
  assert.equal(box(render(task(edit))).hasAttribute("disabled"), true);
});

test("a column of numbers lines up on the right", () => {
  const row = (t: string, ...cells: string[]) => ({ t: "tr", c: cells.map((c) => ({ t, c: [c] })) });
  const root = render([
    { t: "table", c: [{ t: "thead", c: [row("th", "Port", "Speed", "Address")] }, { t: "tbody", c: [row("td", "1", "2.5 Gb", "10.0.0.1")] }] },
  ]);
  assert.deepEqual([...root.querySelectorAll("td")].map((c) => c.className), ["", "to-right", ""]);
});

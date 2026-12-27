import assert from "node:assert/strict";
import { test } from "node:test";
import { day, isPage, sectionOf, type Page } from "./page.ts";

const page: Page = {
  path: "network/router",
  title: "Router",
  intro: [{ t: "p", c: ["Start ", { t: "strong", id: "top", c: ["here"] }] }],
  sections: [
    { id: "wifi", title: "Wifi", nodes: [] },
    { id: "upkeep", title: "Upkeep", nodes: [{ t: "note", c: [{ t: "h3", id: "yearly", c: ["Yearly"] }] }] },
  ],
};

test("isPage accepts a page and refuses anything else", () => {
  assert.ok(isPage(page));
  for (const bad of [null, undefined, "x", {}, { ...page, intro: "x" }, { ...page, sections: [null] }, { ...page, sections: [{ title: "x" }] }]) {
    assert.equal(isPage(bad), false);
  }
});

test("sectionOf finds the section an anchor is in", () => {
  assert.equal(sectionOf(page, "wifi"), 0);
  assert.equal(sectionOf(page, "yearly"), 1);
  assert.equal(sectionOf(page, "top"), -1);
  assert.equal(sectionOf(page, "nowhere"), null);
});

test("day writes a date the same way in every time zone", () => {
  assert.equal(day("2026-03-14"), "14 Mar 2026");
  assert.equal(day("2026-13-40"), "2026-13-40");
  assert.equal(day("spring 2026"), "spring 2026");
});

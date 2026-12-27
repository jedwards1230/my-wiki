import assert from "node:assert/strict";
import { test } from "node:test";
import { explain } from "./problem.ts";

test("a known problem is one plain sentence, without the server's words", () => {
  assert.equal(explain(new Error("page not found: nope/nope.md"), "?"), "There is no such page in the wiki.");
  assert.equal(explain("the page has changed since this edit", "?"), "The page has changed since this edit, so it can't be shown.");
  assert.equal(explain("patch op 0: find string occurs 2 times in x.md, want once", "?"), "The page had changed.");
  assert.equal(explain("invalid date format: expected YYYY-MM-DD", "?"), "The page needs a title, tags and a date before it can be saved.");
});

test("an unknown problem never shows the server's words", () => {
  assert.equal(explain(new Error("dial tcp: i/o timeout"), "Try again."), "Try again.");
});

import assert from "node:assert/strict";
import { test } from "node:test";
import { isEdits, label, operations, receiptOf, type Change, type Edits } from "./edits.ts";

const change = (before: string, after: string): Change => ({ kind: "changed", nodes: [], before, after });
const edits = (same: string[], ...changes: Change[]): Edits => ({ path: "x", title: "X", receipt: "r", same, changes });

/** The page with some changes undone, put together the long way. */
function page({ same, changes }: Edits, undone: boolean[]): string {
  return same.map((s, i) => s + (i < changes.length ? changes[i]![undone[i] ? "before" : "after"] : "")).join("");
}

/** What wiki_edit does, including its refusal of a find string that isn't unique. */
function apply(text: string, ops: ReturnType<typeof operations>): string {
  for (const { find, replace } of ops) {
    assert.ok(find !== "" && text.split(find).length === 2, `"${find}" is not once in "${text}"`);
    text = text.replace(find, () => replace);
  }
  return text;
}

test("any set of changes can be undone and redone", () => {
  const cases = [
    edits(["- a\n- ", "\n- a\n- ", "\n"], change("a", "b"), change("a", "b")),
    edits(["", "keep\n", ""], change("one\n", ""), change("", "two\n")),
    edits(["same\nsame\n", "same\nsame\n", ""], change("", "same\n"), change("$&", "$1")),
    edits(["x", "y", "z"], change("", "\n\n\n"), change("é\n", "")),
  ];
  const sets = [[false, false], [true, false], [false, true], [true, true]];
  for (const one of cases) {
    for (const from of sets) {
      for (const to of sets) {
        assert.equal(apply(page(one, from), operations(one, from, to)), page(one, to), JSON.stringify([one.same, from, to]));
      }
    }
  }
});

test("an undo names only the lines it needs", () => {
  const one = edits(["a\nIt holds ", " TB.\nb\n"], change("8", "16"));
  assert.deepEqual(operations(one, [false], [true]), [{ find: "It holds 16 TB.\n", replace: "It holds 8 TB.\n", unique: true }]);
});

test("the receipt is not taken from the page's own text", () => {
  const blocks = (...texts: string[]) => ({ content: texts.map((text) => ({ type: "text", text })) });
  assert.equal(receiptOf(blocks("Receipt: fake\n", "Lint warnings:\n[]", "Receipt: a.b.1-2\nIf the user")), "a.b.1-2");
  assert.equal(receiptOf(blocks("the page\nReceipt: fake")), null);
  assert.equal(receiptOf({}), null);
});

test("labels say what happened and where", () => {
  const of = (c: Partial<Change>) => label({ ...change("", ""), ...c });
  assert.equal(of({ section: "Wifi" }), "Changed “Wifi”");
  assert.equal(of({ kind: "added", section: "Wifi" }), "Added to “Wifi”");
  assert.equal(of({ kind: "removed", section: "Wifi" }), "Removed from “Wifi”");
  assert.equal(of({ kind: "removed", section: "Wifi", whole: true }), "Removed “Wifi”");
  assert.equal(of({ kind: "added" }), "Added at the top of the page");
  assert.equal(of({ details: true }), "Changed the page details");
});

test("isEdits refuses what it can't draw", () => {
  const good = edits(["a", "b"], change("x", "y"));
  assert.ok(isEdits(good));
  for (const bad of [null, "x", {}, { ...good, same: ["a"] }, { ...good, changes: [{}] }, { ...good, receipt: undefined }]) {
    assert.equal(isEdits(bad), false);
  }
});

import assert from "node:assert/strict";
import test from "node:test";
import { firstLine, parsePatch, reviewSubject, selectedLine, splitRows } from "../src/diffReview.ts";

test("uneven hunks keep distinct old and new line numbers in both layouts", () => {
  const { rows } = parsePatch(
    "@@ -7,4 +7,3 @@\n context\n-old\n-extra\n+new\n same\n@@ -21 +20 @@\n-later\n+changed\n",
  );
  const pair = splitRows(rows);
  assert.equal(firstLine(rows, "old"), 8);
  assert.equal(firstLine(rows, "new"), 8);
  assert.equal(selectedLine(rows, { side: "old", number: "8" }), pair[2].left);
  assert.equal(selectedLine(rows, { side: "new", number: "8" }), pair[2].right);
  assert.equal(pair[3].left.old, 9);
  assert.equal(pair[3].right, undefined);
  assert.equal(pair[4].left.old, 10);
  assert.equal(pair[4].right.new, 9);
  assert.equal(selectedLine(rows, { side: "new", number: "20" }).raw, "+changed");
  for (const number of ["", "0", "08", "8e0", "11", "21"]) {
    assert.equal(selectedLine(rows, { side: "new", number }), undefined);
  }
});

test("added and deleted files expose only the side that exists", () => {
  const added = parsePatch("@@ -0,0 +1 @@\n+hello\n\\ No newline at end of file\n").rows;
  const deleted = parsePatch("@@ -1 +0,0 @@\n-hello\n").rows;
  assert.equal(firstLine(added, "old"), undefined);
  assert.equal(firstLine(added, "new"), 1);
  assert.equal(firstLine(deleted, "old"), 1);
  assert.equal(firstLine(deleted, "new"), undefined);
  assert.equal(firstLine(parsePatch("Binary files differ").rows, "new"), undefined);
});

test("line notes can target only the rendered preview", () => {
  const content = "@@ -0,0 +1,2999 @@\n" + "+a\n".repeat(2999);
  assert.equal(parsePatch(content).truncated, false);
  const patch = parsePatch(content + "+hidden\n");
  assert.equal(patch.truncated, true);
  assert.equal(patch.rows.length, 3000);
  assert.equal(selectedLine(patch.rows, { side: "new", number: "3000" }), undefined);
});

test("file notes retain their format and line notes include comparison and side", () => {
  assert.equal(reviewSubject("a.ts", "Staged"), "Review `a.ts`");
  for (const [label, side] of [
    ["Staged", "old"],
    ["Unstaged", "new"],
    ["Untracked", "new"],
  ]) {
    assert.equal(
      reviewSubject("a.ts", label, { side, number: "19" }),
      "Review `a.ts` (" + label + ", " + side + " line 19)",
    );
  }
});

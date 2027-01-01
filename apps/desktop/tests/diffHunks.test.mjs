import assert from "node:assert/strict";
import test from "node:test";
import { parsePatch, splitRows } from "../src/diffReview.ts";

test("numbered hunk headers match between unified and split views", () => {
  const patch = parsePatch(
    "@@ -1 +1,2 @@\n-before\n+@@ -1 +1 @@\n+after\n@@ -20 +21 @@\n-later\n+changed\n\\ No newline at end of file\n",
  );
  assert.equal(patch.hunks, 2);
  assert.deepEqual(patch.rows.map((row) => row.hunk).filter(Boolean), [1, 2]);
  assert.deepEqual(
    splitRows(patch.rows)
      .map(({ left }) => left?.hunk)
      .filter(Boolean),
    [1, 2],
  );
  assert.equal(patch.additions, 3);
});

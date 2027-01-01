import assert from "node:assert/strict";
import test from "node:test";
import { readFiles, withFiles, displayMessage } from "../src/attachments.ts";

test("prompt recall excludes the contents of attached files", async () => {
  const files = await readFiles([new File(["one\n"], 'a"b.txt'), new File(["two"], "b.txt")], []);
  const content = withFiles("inspect these", files);
  const message = displayMessage({ role: "user", content });
  assert.equal(message.content, "inspect these");
  assert.deepEqual(message.attachments, files);
  assert.equal(displayMessage({ role: "assistant", content }).content, content);
});

test("attachment limits include pending files", async () => {
  const file = new File(["note"], "test.txt");
  await assert.rejects(readFiles([file], Array(10).fill(file)), /10 files/);
  await assert.rejects(readFiles([file], [{ size: 256 * 1024 }]), /256 KiB/);
  await assert.rejects(readFiles([new File([new Uint8Array([0])], "binary")], []), /UTF-8/);
});

test("media stays out of recall and round trips through Space", async () => {
  const { asFile, imageURL } = await import("../src/attachments.ts");
  const bytes = new Uint8Array(49153).fill(248);
  const files = await readFiles(
    [new File([bytes], "shot.png"), new File(["%PDF-1.4\n%%EOF"], "brief.pdf"), new File(["note"], "a.txt")],
    [],
  );
  const content = withFiles("read", files);
  assert.equal(content, withFiles("read", [files[2]]));
  const row = displayMessage({ role: "user", content, media: files.slice(0, 2) });
  assert.equal(row.content, "read");
  assert.equal(row.attachments.length, 3);
  assert.deepEqual(new Uint8Array(await asFile(files[0]).arrayBuffer()), bytes);
  assert.equal(files[1].mediaType, "application/pdf");
  assert.equal(imageURL(files[1]), undefined);
  assert.match(imageURL(files[0]), /^data:image\/png;base64,/);
  await assert.rejects(
    readFiles([new File([bytes], "shot.png")], [{ size: 20 * 1024 * 1024, data: "xx" }]),
    /20 MiB/,
  );
});

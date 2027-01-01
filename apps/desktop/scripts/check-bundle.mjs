// Run against the installed/extracted package, including the signed macOS app.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { once } from "node:events";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";

const [, , dir, arch] = process.argv;
assert.equal(process.arch, arch, "Node must run natively on the expected architecture");
const windows = process.platform === "win32";
function checkBinary(name) {
  const file = resolve(dir, name + (windows ? ".exe" : ""));
  const data = readFileSync(file);
  if (windows) {
    const offset = data.readUInt32LE(0x3c);
    assert.equal(data.readUInt32LE(offset), 0x4550, "expected PE");
    assert.equal(data.readUInt16LE(offset + 4), { x64: 0x8664, arm64: 0xaa64 }[arch], file);
  } else if (process.platform === "darwin") {
    assert.equal(data.readUInt32LE(), 0xfeedfacf, "expected Mach-O 64");
    assert.equal(data.readUInt32LE(4), { x64: 0x1000007, arm64: 0x100000c }[arch], file);
  } else {
    assert.equal(data.readUInt32BE(), 0x7f454c46, "expected ELF");
    assert.equal(data.readUInt16LE(18), { x64: 62, arm64: 183 }[arch], file);
  }
  console.log(name, process.platform, arch);
  return file;
}
checkBinary("conduit-code");
const binary = checkBinary("conduit");
const version = readFileSync(new URL("../../../VERSION", import.meta.url), "utf8").trim();
const reported = execFileSync(binary, ["version"], { encoding: "utf8", timeout: 10000 });
assert.ok(reported.startsWith("conduit " + version + " ("), "Unexpected sidecar version: " + reported);
const home = mkdtempSync(resolve(tmpdir(), "conduit-package-"));
const info = resolve(home, "port.json");
const token = randomBytes(24).toString("hex");
const child = spawn(binary, ["--serve", "--parent-stdin", "--port-file", info], {
  cwd: home, stdio: ["pipe", "ignore", "inherit"], timeout: 30000,
  env: { ...process.env, HOME: home, USERPROFILE: home, APPDATA: home, LOCALAPPDATA: home,
    XDG_CONFIG_HOME: home, CONDUIT_SIDECAR_TOKEN: token },
});
const closed = once(child, "close");
try {
  await Promise.race([
    closed.then(() => { throw new Error("Sidecar exited before startup"); }),
    (async () => {
      for (let i = 0; i < 200; i++) {
        if (existsSync(info)) return;
        if (child.exitCode !== null) break;
        await delay(50);
      }
      throw new Error("Missing sidecar handshake");
    })(),
  ]);
  const server = JSON.parse(readFileSync(info, "utf8"));
  assert.ok(server.token === token, "Unexpected sidecar token");
  const url = "http://127.0.0.1:" + server.port + "/api/runs";
  assert.equal((await fetch(url, { signal: AbortSignal.timeout(5000) })).status, 401);
  const runs = await fetch(url, {
    headers: { Authorization: "Bearer " + token }, signal: AbortSignal.timeout(5000),
  });
  assert.equal(runs.status, 200);
  await runs.json();
  child.stdin.end();
  assert.deepEqual(await closed, [0, null], "Sidecar failed to exit cleanly");
  console.log("Sidecar authenticated, rejected anonymous access and stopped on stdin EOF");
} finally {
  if (child.exitCode === null) child.kill();
  await closed.catch(() => {});
  rmSync(home, { recursive: true, force: true });
}

import test from "node:test";
import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";

const root = new URL("../../../", import.meta.url);
const read = (path) => readFileSync(new URL(path, root), "utf8");
const inventory = read("docs/DESKTOP-CLI-PARITY.md").replaceAll("\r\n", "\n");
const names = (text, regex) => Array.from(text.matchAll(regex), (match) => match[1]);
const row = (key) =>
  inventory
    .split("\n")
    .find((line) => line.startsWith(key + ": "))
    .split(" ")
    .slice(1);

test("every literal CLI command has one desktop classification", () => {
  const commands = readdirSync(new URL("internal/commands/", root))
    .filter((path) => path.endsWith(".go") && !path.endsWith("_test.go"))
    .flatMap((path) => names(read("internal/commands/" + path), /\bName:\s*"([^"]+)"/g));
  const documented = inventory
    .split("\n")
    .filter((line) => line.startsWith("|"))
    .flatMap((line) => names(line.split("|")[2], /`\/([^`]+)`/g));
  assert.deepEqual(documented.sort(), [...new Set(commands)].sort());
});

test("CLI modes and agent events stay inventoried", () => {
  assert.deepEqual(row("Modes"), names(read("cmd/conduit/main.go"), /^\tcase "([^"]+)":/gm));
  assert.deepEqual(
    row("Events"),
    names(read("internal/agent/loop.go"), /^\tEvent(\w+)\s+(?:EventType|\/\/)/gm),
  );
});

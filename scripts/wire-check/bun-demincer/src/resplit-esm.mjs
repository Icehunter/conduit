#!/usr/bin/env node
/**
 * resplit-esm.mjs — Module-Level Splitter for code-split ESM Bun bundles
 *
 * Newer Bun builds (Claude Code >= 2.1.259) no longer emit a single monolithic
 * file with inlined y()/h() CommonJS wrappers (that's what resplit.mjs parses).
 * Instead `extract.mjs` already writes one file per bundler chunk, each a real
 * ES module with genuine import/export statements. This script turns that
 * chunk pile into the same resplit/ directory shape resplit.mjs produces, so
 * every downstream stage (match-vendors.mjs, deobfuscate.mjs, and the manual
 * extract-deps/cluster-graph/organize steps) works unchanged.
 *
 * Usage:
 *   node resplit-esm.mjs <extracted-dir> [output-dir]
 *
 * Output: identical shape to resplit.mjs — see that file's header comment.
 */

import { readFileSync, writeFileSync, mkdirSync, existsSync } from "fs";
import { join } from "path";

const extractedDir = process.argv[2];
const outDir = process.argv[3] || "./resplit";

if (!extractedDir) {
  console.error("Usage: node resplit-esm.mjs <extracted-dir> [output-dir]");
  process.exit(1);
}

const manifestPath = join(extractedDir, "manifest.json");
if (!existsSync(manifestPath)) {
  console.error(`manifest.json not found in ${extractedDir}`);
  process.exit(1);
}
const srcManifest = JSON.parse(readFileSync(manifestPath, "utf-8"));

function relPathFor(name) {
  return name.replace(/^\/\$bunfs\/root\//, "").replace(/^\$bunfs\/root\//, "");
}

// ─── Step 1: Select the app+vendor ESM module set from the manifest ────────
// loader 1 = js, format 1 = esm (see extract.mjs's loaderNames/formatNames).
// This is authoritative — unlike a glob, it can't accidentally pick up
// non-module assets (chart.umd.min.js is a UMD bundle -> format 2/cjs; skill
// docs are loader 5; native addons are loader 10).

const entryRelPath = relPathFor(srcManifest.entryPoint);
const candidates = (srcManifest.modules || []).filter((m) => m.loader === 1 && m.format === 1);

console.log(`Found ${candidates.length} ESM modules in manifest (entry: ${entryRelPath})`);

mkdirSync(outDir, { recursive: true });

const modules = [];
for (const cand of candidates) {
  const relPath = relPathFor(cand.name);
  const filePath = join(extractedDir, relPath);
  if (!existsSync(filePath)) {
    console.warn(`  WARN: module listed in manifest but missing on disk: ${relPath}`);
    continue;
  }
  const content = readFileSync(filePath, "utf-8");
  modules.push({
    origName: relPath.replace(/\.js$/, ""),
    relPath,
    isEntry: relPath === entryRelPath,
    content,
    size: content.length,
  });
}

// ─── Step 2: Extract this module's own named exports ───────────────────────
// `export{local as Public, other}` — prefer the aliased (public) name, since
// bun preserves the original export identifier there even after minifying
// the local binding. Excludes re-exports (`export{...} from "..."`), which
// are captured separately as dependencies.

const GENERIC_NAMES = new Set([
  "call", "default", "get", "set", "init", "run", "then", "next",
  "done", "type", "name", "value", "data", "error", "result", "options",
  "config",
]);

function extractExports(content) {
  const exports = {}; // publicName -> localName
  const namedRe = /export\s*\{([^}]*)\}(?!\s*from)/g;
  for (const m of content.matchAll(namedRe)) {
    for (const part of m[1].split(",")) {
      const p = part.trim();
      if (!p) continue;
      const asMatch = p.match(/^([A-Za-z_$][\w$]*)\s+as\s+([A-Za-z_$][\w$]*|default)$/);
      if (asMatch) exports[asMatch[2]] = asMatch[1];
      else {
        const identMatch = p.match(/^([A-Za-z_$][\w$]*)$/);
        if (identMatch) exports[identMatch[1]] = identMatch[1];
      }
    }
  }
  if (/export\s+default\b/.test(content) && !("default" in exports)) {
    exports.default = "default";
  }
  return exports;
}

function pickPrimaryName(exportNames) {
  let primaryName = null;
  let bestLen = 0;
  for (const name of exportNames) {
    if (GENERIC_NAMES.has(name)) continue;
    if (name.length <= 2) continue;
    if (name.length > bestLen) {
      bestLen = name.length;
      primaryName = name;
    }
  }
  return primaryName;
}

let totalExports = 0;
let namedModules = 0;
for (const mod of modules) {
  mod.exports = extractExports(mod.content);
  mod.exportNames = Object.keys(mod.exports);
  mod.primaryName = pickPrimaryName(mod.exportNames);
  totalExports += mod.exportNames.length;
  if (mod.primaryName) namedModules++;
}
console.log(
  `Exports: ${totalExports} total across ${modules.length} modules, ${namedModules} have a primary name`,
);

// ─── Step 3: Extract dependency specifiers ──────────────────────────────────
// Static import/export-from/dynamic-import specifiers, resolved against the
// known module set. Bare specifiers (node builtins, e.g. "fs") that don't
// resolve to a known module are dropped.

function extractSpecifiers(content) {
  const specs = new Set();
  const importRe = /\bimport\s*(?:[^'"();]+?\s*from\s*)?["']([^"']+)["']/g;
  const exportFromRe = /\bexport\s*(?:\*(?:\s+as\s+[A-Za-z_$][\w$]*)?|\{[^}]*\})\s*from\s*["']([^"']+)["']/g;
  const dynImportRe = /\bimport\(\s*["']([^"']+)["']\s*\)/g;
  for (const m of content.matchAll(importRe)) specs.add(m[1]);
  for (const m of content.matchAll(exportFromRe)) specs.add(m[1]);
  for (const m of content.matchAll(dynImportRe)) specs.add(m[1]);
  return [...specs];
}

const byRelPath = new Map(modules.map((m) => [m.relPath, m]));
let totalEdges = 0;
for (const mod of modules) {
  const specs = extractSpecifiers(mod.content);
  const deps = new Set();
  for (const spec of specs) {
    if (!spec.startsWith("/$bunfs/root/") && !spec.startsWith("$bunfs/root/")) continue;
    const targetRel = relPathFor(spec);
    const target = byRelPath.get(targetRel);
    if (target && target !== mod) deps.add(target.origName);
  }
  mod.deps = [...deps];
  totalEdges += mod.deps.length;
}
const avgDeps = modules.length > 0 ? (totalEdges / modules.length).toFixed(1) : 0;
console.log(`Dependency graph: ${totalEdges} edges, avg ${avgDeps} deps/module`);

// ─── Step 4: Assign filenames (deterministic order: entry last as 99-main.js) ──

const nonEntry = modules.filter((m) => !m.isEntry).sort((a, b) => a.relPath.localeCompare(b.relPath));
const entryMod = modules.find((m) => m.isEntry) || null;

let modIdx = 1;
for (const mod of nonEntry) {
  const idxStr = String(modIdx).padStart(4, "0");
  const suffix = mod.primaryName ? `_${mod.primaryName}` : "";
  mod.file = `${idxStr}${suffix}.js`;
  mod.index = modIdx;
  modIdx++;
}
if (entryMod) {
  entryMod.file = "99-main.js";
  entryMod.index = modIdx;
}

// ─── Step 5: Write output files ─────────────────────────────────────────────

for (const mod of nonEntry) {
  const header = `// resplit: esm module ${mod.origName} | exports: ${mod.exportNames.join(", ") || "(none)"} | deps: ${mod.deps.join(", ") || "(none)"}\n`;
  writeFileSync(join(outDir, mod.file), header + mod.content);
}
console.log(`  ${nonEntry.length} module files written`);

if (entryMod) {
  writeFileSync(join(outDir, entryMod.file), entryMod.content);
  console.log(`  ${entryMod.file} (${(entryMod.size / 1024).toFixed(1)}KB)`);
}

// ─── Step 6: Build manifest.json / graph.json (same shape as resplit.mjs) ──

const manifestModules = {};
const graphModules = {};
for (const mod of modules) {
  manifestModules[mod.origName] = {
    index: mod.index,
    file: mod.file,
    type: "esm",
    exports: mod.exportNames,
    primaryName: mod.primaryName,
    vendor: false,
    deps: mod.deps,
    srcLine: 1,
    size: mod.size,
  };
  graphModules[mod.origName] = {
    deps: mod.deps,
    type: "esm",
  };
}

const fileOrder = [...nonEntry.map((m) => m.file), ...(entryMod ? [entryMod.file] : [])];
const sourceOrder = [
  ...nonEntry.map((m) => ({ type: "module", name: m.origName, file: m.file })),
  ...(entryMod ? [{ type: "main", file: entryMod.file }] : []),
];

const graph = {
  modules: graphModules,
  stats: {
    totalModules: modules.length,
    totalEdges,
    avgDeps: parseFloat(avgDeps),
    cjsModules: 0,
    esmModules: modules.length,
  },
};
writeFileSync(join(outDir, "graph.json"), JSON.stringify(graph, null, 2));
console.log(`  graph.json (${modules.length} modules, ${totalEdges} edges)`);

const manifest = {
  _meta: {
    source: extractedDir,
    sourceSize: modules.reduce((sum, m) => sum + m.size, 0),
    wrapperOffset: 0,
    generatedAt: new Date().toISOString(),
    tool: "resplit-esm.mjs",
  },
  fileOrder,
  sourceOrder,
  modules: manifestModules,
  stats: graph.stats,
};
writeFileSync(join(outDir, "manifest.json"), JSON.stringify(manifest, null, 2));

// ─── Summary ────────────────────────────────────────────────────────────────

console.log(`\n=== Summary ===`);
console.log(`Total modules: ${modules.length}`);
console.log(`  Named (have primaryName): ${namedModules}`);
console.log(`  Anonymous: ${modules.length - namedModules}`);
console.log(`Total files: ${fileOrder.length}`);
console.log(`Dependency graph: ${totalEdges} edges`);
console.log(`Output: ${outDir}/`);
console.log("Done!");

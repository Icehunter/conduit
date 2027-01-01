export interface Line {
  hunk?: number;
  old?: number;
  new?: number;
  kind: "meta" | "same" | "add" | "remove";
  raw: string;
}

export function parsePatch(text: string) {
  let before = 0,
    after = 0,
    additions = 0,
    deletions = 0;
  let inHunk = false;
  let hunks = 0;
  const rows: Line[] = [];
  // Bound DOM size independently of the sidecar's byte limit.
  const lines = text.split("\n", 3001);
  for (const raw of lines.slice(0, 3000)) {
    if (!raw) continue;
    const header = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(raw);
    if (header) {
      before = Number(header[1]);
      after = Number(header[2]);
      inHunk = true;
      rows.push({ kind: "meta", raw, hunk: ++hunks });
      continue;
    } else if (raw.startsWith("diff ")) inHunk = false;
    if (inHunk && raw.startsWith("-")) {
      rows.push({ kind: "remove", old: before++, raw });
      deletions++;
    } else if (inHunk && raw.startsWith("+")) {
      rows.push({ kind: "add", new: after++, raw });
      additions++;
    } else if (inHunk && raw.startsWith(" ")) {
      rows.push({ kind: "same", old: before++, new: after++, raw });
    } else if (!/^(diff --git |index |--- |\+\+\+ )/.test(raw)) {
      rows.push({ kind: "meta", raw });
    }
  }
  return { rows, additions, deletions, hunks, truncated: lines.length > 3000 && lines[3000] !== "" };
}

export function splitRows(rows: Line[]) {
  const pairs: { left?: Line; right?: Line }[] = [];
  for (let i = 0; i < rows.length;) {
    const row = rows[i];
    if (row.kind === "same" || row.kind === "meta") {
      pairs.push({ left: row, right: row });
      i++;
      continue;
    }
    const start = i;
    while (rows[i]?.kind === "remove") i++;
    const middle = i;
    while (rows[i]?.kind === "add") i++;
    for (let j = 0; j < Math.max(middle - start, i - middle); j++) {
      pairs.push({
        left: start + j < middle ? rows[start + j] : undefined,
        right: middle + j < i ? rows[middle + j] : undefined,
      });
    }
  }
  return pairs;
}

export type Side = "old" | "new";
export type LineTarget = { side: Side; number: string };

export function firstLine(rows: Line[], side: Side) {
  const changed = side === "old" ? "remove" : "add";
  return (rows.find((r) => r.kind === changed) ?? rows.find((r) => r[side] != null))?.[side];
}

export function selectedLine(rows: Line[], target?: LineTarget) {
  if (!target || !/^[1-9]\d*$/.test(target.number)) return;
  const n = Number(target.number);
  return rows.find((r) => r[target.side] === n);
}

export function reviewSubject(path: string, comparison: string, target?: LineTarget) {
  const file = "Review `" + path + "`";
  return target ? file + " (" + comparison + ", " + target.side + " line " + target.number + ")" : file;
}

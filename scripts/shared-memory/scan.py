"""Project visible Conduit messages to the shared rack memory queue."""

import datetime as dt
import gzip
import hashlib
import http.client
import json
import re
import subprocess
import sys
import unicodedata
import uuid
from pathlib import Path

ROOT = Path.home() / ".conduit/projects"
BASE = Path.home() / ".config/conduit-memory"
BLOCKED = (
    "<system-reminder",
    "<command-name",
    "<local-command",
    "<tool_result",
    "<task-notification",
    "<environment_context",
    "<turn_aborted",
    "<user_instructions",
    "<apps_instructions",
    "<plugins_instructions",
    "<skills_instructions",
    "<collaboration_mode",
    "<honcho-memory",
    "<hindsight",
    "# AGENTS.md instructions",
)


def visible(path, imported=False):
    skip = 0
    with path.open("rb") as stream:
        for line in stream:
            if not line.endswith(b"\n"):
                raise ValueError("incomplete record")
            try:
                entry = json.loads(line)
            except ValueError:
                if line.strip():
                    raise
                continue
            if not isinstance(entry, dict):
                continue
            kind = entry.get("type")
            if kind == "compact_boundary":
                skip = entry.get("tailLen", 0) + 1
                continue
            if kind == "message" and skip:
                skip -= 1
                continue
            if kind != "message" and (imported or kind not in ("user", "assistant")):
                continue
            if entry.get("isMeta") or entry.get("isCompactSummary"):
                continue
            msg = entry.get("message") or {}
            role = msg.get("role", kind)
            content = msg.get("content")
            if isinstance(content, list):
                content = "\n".join(
                    x.get("text", "")
                    for x in content
                    if isinstance(x, dict) and x.get("type") == "text"
                )
            if role not in ("user", "assistant") or not isinstance(content, str):
                continue
            if role == "user":
                content = re.sub(
                    r"(?s)<file_content path=[^>]*>.*?(?:</file_content>|$)",
                    "",
                    content,
                )
            text = content.replace("\x00", "").strip()
            if not text or text.startswith(BLOCKED):
                continue
            text = re.sub(
                r"(?i)\b(?:arc_|sk-|ghp_|github_pat_|xox[baprs]-|AKIA)[a-z0-9_-]{14,}",
                "[redacted]",
                text,
            )
            text = re.sub(
                r"(?i)\b(bearer|password|api[_-]?key|token|secret)([\s:=]+)[^\s,;]{8,}",
                r"\1\2[redacted]",
                text,
            )
            text = re.sub(
                r"(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----",
                "[redacted]",
                text,
            )
            stamp = entry.get("timestamp")
            if entry.get("ts"):
                stamp = dt.datetime.fromtimestamp(
                    entry["ts"] / 1000, dt.UTC
                ).isoformat()
            yield {
                "role": role,
                "text": text,
                "timestamp": stamp,
                "id": entry.get("uuid"),
            }


def bank(cwd):
    result = subprocess.run(
        [
            "git",
            "-C",
            str(cwd),
            "rev-parse",
            "--path-format=absolute",
            "--git-common-dir",
        ],
        check=False,
        capture_output=True,
        text=True,
        timeout=4,
    )
    if result.returncode == 0:
        cwd = Path(result.stdout.strip()).parent
    elif "not a git repository" not in result.stderr:
        raise ValueError("cannot resolve git root")
    return "coding-agent::" + unicodedata.normalize("NFC", cwd.name)


def slug(path):
    return re.sub("[^a-zA-Z0-9]", "-", str(path))


def resolve(folder, config):
    if folder in config["aliases"]:
        return config["aliases"][folder]
    # Conduit encodes both hyphens and slashes as hyphens. Match existing
    # directories instead of splitting on the last dash.
    candidates = [Path("/")]
    for parent in candidates:
        if slug(parent) == folder:
            continue
        try:
            for child in parent.iterdir():
                prefix = slug(child)
                if (
                    (prefix == folder or folder.startswith(prefix + "-"))
                    and child.is_dir()
                    and not child.is_symlink()
                ):
                    candidates.append(child)
        except PermissionError:
            continue
    exact = {p.resolve() for p in candidates if slug(p) == folder}
    if len(exact) != 1:
        raise ValueError("ambiguous directory")
    return bank(exact.pop())


def main():
    config = json.loads((BASE / "config.json").read_text())
    for parent in sorted(ROOT.iterdir()):
        if not parent.is_dir() or parent.is_symlink():
            continue
        try:
            name = resolve(parent.name, config)
        except ValueError:
            name = "?"
        files = [p for p in parent.glob("*.jsonl") if not p.is_symlink()]
        if files:
            print(parent.name, name, len(files), flush=True)


def rack(path, body=None):
    conn = http.client.HTTPConnection("127.0.0.1", 17480, timeout=25)
    try:
        token = (BASE.parent / "claude-rack/token").read_text().strip()
        conn.request(
            "POST" if body else "GET", "/" + path, body, {"Authorization": token}
        )
        response = conn.getresponse()
        if response.status != 200:
            raise OSError(f"rack HTTP {response.status}")
        return json.loads(response.read())
    finally:
        conn.close()


def signature(paths):
    return [[p.parent.name, p.stat().st_mtime_ns, p.stat().st_size] for p in paths]


def merge(paths, imported):
    # A moved project can have two copies of one session. Preserve repeats
    # within a file while taking the union across copies.
    from collections import Counter

    seen = Counter()
    for path in paths:
        current = Counter()
        for turn in visible(path, imported):
            key = (turn["id"], turn["role"], turn["timestamp"], turn["text"])
            current[key] += 1
            if current[key] > seen[key]:
                yield turn
        seen |= current


def sync():
    config = json.loads((BASE / "config.json").read_text())
    checkpoint = BASE / "checkpoint.json"
    saved = json.loads(checkpoint.read_text()) if checkpoint.exists() else {}
    groups = {}
    for parent in sorted(ROOT.iterdir()):
        if not parent.is_dir() or parent.is_symlink():
            continue
        for p in parent.glob("*.jsonl"):
            if p.is_symlink() or not p.is_file():
                continue
            try:
                sid = str(uuid.UUID(p.stem))
            except ValueError:
                continue
            groups.setdefault(sid, []).append(p)
    imported = None
    banks = {}
    errors = 0
    for sid, paths in sorted(
        groups.items(), key=lambda x: -max(p.stat().st_mtime for p in x[1])
    ):
        sig = signature(paths)
        if saved.get(sid, {}).get("sig") == sig and saved[sid].get("format") == 2:
            continue
        if imported is None:
            imported = {
                Path(r[2]).stem
                for r in rack("index")
                if r[2] and r[2].startswith("projects/")
            }
        try:
            for p in paths:
                if p.parent.name not in banks:
                    banks[p.parent.name] = resolve(p.parent.name, config)
            names = {banks[p.parent.name] for p in paths}
            if len(names) != 1:
                raise ValueError("conflicting banks")
            name = names.pop()
            turns = list(merge(paths, sid in imported))
            if sig != signature(paths):
                continue
            if turns:
                raw = json.dumps(
                    {"id": sid, "bank": name, "turns": turns}, ensure_ascii=False
                ).encode()
                rev = int(hashlib.sha256(raw).hexdigest()[:15], 16)
                if rack("conduit-memory", gzip.compress(raw, 1)) != rev:
                    raise ValueError("revision mismatch")
            saved[sid] = {
                "format": 2,
                "sig": sig,
                "bank": name,
                "count": len(turns),
                "imported": sid in imported,
            }
            temp = checkpoint.with_suffix(".tmp")
            temp.write_text(json.dumps(saved))
            temp.replace(checkpoint)
        except (
            ValueError,
            TypeError,
            KeyError,
            OSError,
            subprocess.TimeoutExpired,
            http.client.HTTPException,
        ) as exc:
            print(
                sid,
                type(exc).__name__,
                str(exc) if type(exc) == OSError else "",
                flush=True,
            )
            errors += 1
            if isinstance(exc, ConnectionError):
                break
    if imported is not None:
        print(
            len(saved),
            "checked",
            sum(s["count"] for s in saved.values()),
            "turns",
            errors,
            "errors",
            flush=True,
        )
    return int(errors > 0)


if __name__ == "__main__":
    sys.exit(sync() if sys.argv[1:] == ["--sync"] else main())

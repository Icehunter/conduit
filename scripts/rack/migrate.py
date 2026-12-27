"""Publish transcripts without changing the originals. Verify every byte on readback."""

import concurrent.futures
import gzip
import hashlib
import http.client
import json
import os
import urllib.parse
from pathlib import Path

root = Path.home() / ".conduit/projects"
token = (Path.home() / ".config/claude-rack/token").read_text().strip()


def send(params, body=None):
    c = http.client.HTTPConnection("127.0.0.1", 17480, timeout=300)
    headers = {"Authorization": token}
    if body:
        headers["Content-Length"] = str(os.fstat(body.fileno()).st_size)
    c.request(
        "POST" if body else "GET",
        "/v1/conduit?" + urllib.parse.urlencode(params),
        body,
        headers,
    )
    r = c.getresponse()
    if r.status != 200:
        raise RuntimeError("HTTP " + str(r.status))
    return r


def migrate(path):
    q = dict(project=path.parent.name, sid=path.stem)
    before = path.stat()
    with path.open("rb") as f:
        digest = hashlib.file_digest(f, "sha256").hexdigest()
    if (q["project"], q["sid"]) not in done:
        with path.open("rb") as f:
            n = json.load(
                send(dict(q, op="import", digest=digest, mtime=before.st_mtime), f)
            )
            if n != before.st_size:
                raise ValueError("length mismatch")
    with send(q) as r, gzip.GzipFile(fileobj=r) as gz:
        if hashlib.file_digest(gz, "sha256").hexdigest() != digest:
            raise ValueError("digest mismatch")
    if before.st_mtime_ns != path.stat().st_mtime_ns:
        raise ValueError("source changed")
    return before.st_size


if __name__ == "__main__":
    files = sorted(
        [
            p
            for p in root.glob("*/*.jsonl")
            if not p.is_symlink() and not p.parent.is_symlink()
        ],
        key=lambda p: -p.stat().st_size,
    )
    done = set()
    for project in {p.parent.name for p in files}:
        for item in json.load(send(dict(project=project))):
            done.add((project, item["ID"]))
    print(len(files), "files,", len(done), "already present", flush=True)
    count = total = errors = 0
    with concurrent.futures.ThreadPoolExecutor(4) as pool:
        jobs = {pool.submit(migrate, p): p for p in files}
        for job in concurrent.futures.as_completed(jobs):
            try:
                total += job.result()
                count += 1
                if count % 100 == 0:
                    print(count, total, flush=True)
            except Exception as exc:
                print(jobs[job].name, type(exc).__name__, str(exc)[:48], flush=True)
                errors += 1
    print(count, "verified", total, "bytes", errors, "errors")
    raise SystemExit(bool(errors))

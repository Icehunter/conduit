#!/usr/bin/env python3
"""Check desktop versions, or bump and atomically push one CLI + desktop release."""

import argparse
from pathlib import Path
import re
import subprocess
import sys


DESKTOP = Path("apps/desktop")
TAURI = DESKTOP / "src-tauri"
# Match only the project version. Other Cargo.lock packages can have the same version.
MANIFESTS = {
    DESKTOP / "package.json": r'^  "version": "([^"]+)",$',
    TAURI / "tauri.conf.json": r'^  "version": "([^"]+)",$',
    TAURI / "Cargo.toml": r'^\[package\]\nname = "conduit-code"\nversion = "([^"]+)"$',
    TAURI / "Cargo.lock": r'^\[\[package\]\]\nname = "conduit-code"\nversion = "([^"]+)"$',
}
VERSION = Path("VERSION")
FILES = [VERSION, *MANIFESTS]
PARTS = ["major", "minor", "patch"]


def git(*args):
    return subprocess.check_output(["git", *args], text=True).strip()


def check(version):
    if not re.fullmatch(r"(?:0|[1-9][0-9]*)(?:\.(?:0|[1-9][0-9]*)){2}", version):
        sys.exit("VERSION must contain a version such as 1.2.3")
    for path, pattern in MANIFESTS.items():
        if re.findall(pattern, path.read_text(), re.MULTILINE) != [version]:
            sys.exit(f"{path} must declare exactly one project version matching {version}")


def preflight(tag, head):
    if git("branch", "--show-current") != "main" or git("rev-parse", "HEAD") != head:
        sys.exit("Run the bump from main with no concurrent commits")
    if git("diff", "--cached", "--name-only") or git("status", "--porcelain", "--", *FILES):
        sys.exit("Commit or unstage pending changes and keep the version files clean")
    if git("tag", "--list", tag):
        sys.exit(f"{tag} already exists locally")


def bump(version, part):
    numbers = list(map(int, version.split(".")))
    index = PARTS.index(part)
    numbers[index] += 1
    numbers[index + 1:] = [0] * (2 - index)
    new = ".".join(map(str, numbers))
    tag = f"v{new}"
    head = git("rev-parse", "HEAD")
    preflight(tag, head)
    if input(f"Release CLI and desktop {tag} by pushing main and {tag} to origin? [y/N] ").strip().lower() != "y":
        sys.exit("Aborted")
    refs = git("ls-remote", "--refs", "origin", "refs/heads/main", f"refs/tags/{tag}")
    if refs != f"{head}\trefs/heads/main":
        sys.exit(f"Sync main with origin/main and ensure {tag} is unused on origin")
    preflight(tag, head)
    for path, pattern in MANIFESTS.items():
        content = path.read_text()
        match = re.search(pattern, content, re.MULTILINE)
        path.write_text(content[:match.start(1)] + new + content[match.end(1):])
    VERSION.write_text(new + "\n")
    check(new)
    git("commit", "--only", "-m", f"chore: bump version to {new}", "--", *FILES)
    commit = git("rev-parse", "HEAD")
    git("tag", tag, commit)
    git("push", "--atomic", "--no-follow-tags", "origin",
        f"{commit}:refs/heads/main", f"refs/tags/{tag}:refs/tags/{tag}")
    print(f"Pushed main and {tag}. Follow the Release workflow on GitHub.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["check", *PARTS])
    action = parser.parse_args().action
    version = VERSION.read_text().removesuffix("\n")
    check(version)
    if action == "check":
        print(version)
    else:
        bump(version, action)


if __name__ == "__main__":
    try:
        main()
    except (OSError, subprocess.CalledProcessError, EOFError) as error:
        sys.exit(f"Version operation failed. Inspect local changes and tags before retrying. {error}")

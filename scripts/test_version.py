"""Exercise the Makefile in disposable repositories with local bare origins."""

import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
FILES = ["VERSION", "apps/desktop/package.json", "apps/desktop/src-tauri/tauri.conf.json",
         "apps/desktop/src-tauri/Cargo.toml", "apps/desktop/src-tauri/Cargo.lock"]


class VersionTest(unittest.TestCase):
    def command(self, *args, answer="", success=True):
        result = subprocess.run(args, cwd=self.repo, env=self.env, text=True, input=answer,
                                stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.assertEqual(result.returncode == 0, success, result.stdout)
        return result.stdout.strip()

    def git(self, *args):
        return self.command("git", *args)

    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.repo = Path(work.name) / "work"
        self.repo.mkdir()
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1", GIT_ALLOW_PROTOCOL="file")
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "Release test")
        self.git("config", "user.email", "test@example.invalid")
        for name in ["Makefile", "scripts/version.py", ".github/check-release.sh", *FILES]:
            dest = self.repo / name
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, dest)
        self.git("add", ".")
        self.git("commit", "-qm", "fixture")
        self.git("clone", "--bare", ".", "../origin")
        self.git("remote", "add", "origin", "../origin")
        self.start = self.git("rev-parse", "HEAD")

    def test_release_ref_gate(self):
        self.git("fetch", "origin")
        tag = "v" + self.command("make", "version")
        self.git("tag", tag)
        self.env.update(GITHUB_EVENT_NAME="workflow_dispatch", GITHUB_REF="refs/heads/main")
        gate = ["bash", ".github/check-release.sh"]
        self.command(*gate)
        self.env["GITHUB_REF"] = "refs/tags/" + tag
        self.command(*gate, success=False)
        self.env["GITHUB_EVENT_NAME"] = "push"
        self.command(*gate)
        self.env["GITHUB_REF"] += "-other"
        self.command(*gate, success=False)
        self.env["GITHUB_REF"] = "refs/tags/" + tag
        self.git("commit", "--allow-empty", "-qm", "off main")
        self.command(*gate, success=False)  # HEAD is no longer the tagged commit.
        self.git("tag", "-f", tag)
        self.command(*gate, success=False)  # Tag is now outside origin/main.

    def test_release_commands(self):
        # Auto-following an unrelated annotated tag must not publish it.
        self.git("config", "push.followTags", "true")
        self.git("tag", "-a", "unrelated", "-m", "unrelated")
        makefile = self.repo / "Makefile"
        makefile.write_text(makefile.read_text() + "\n# unrelated change\n")
        major, minor, patch = map(int, self.command("make", "version").split("."))
        for part, version in [("patch", f"{major}.{minor}.{patch + 1}"),
                              ("minor", f"{major}.{minor + 1}.0"), ("major", f"{major + 1}.0.0")]:
            with self.subTest(part=part):
                self.command("make", f"version-{part}", answer="y\n")
                self.assertEqual(self.command("make", "version-check"), version)
                self.assertEqual(self.command("make", "version"), version)
                refs = self.git("ls-remote", "origin", "refs/heads/main", f"refs/tags/v{version}")
                self.assertEqual([line.split()[0] for line in refs.splitlines()],
                                 [self.git("rev-parse", "HEAD")] * 2)
                self.assertCountEqual(self.git("diff", "--name-only", "HEAD^", "HEAD").splitlines(), FILES)
        self.assertEqual(self.git("diff", "--name-only"), "Makefile")
        self.assertFalse(self.git("ls-remote", "origin", "refs/tags/unrelated"))

    def assert_refused(self, answer="y\n"):
        before = self.git("status", "--porcelain"), self.git("tag"), self.git("ls-remote", "origin")
        self.command("make", "version-patch", answer=answer, success=False)
        self.assertEqual(self.start, self.git("rev-parse", "HEAD"))
        self.assertEqual(before, (self.git("status", "--porcelain"), self.git("tag"),
                                  self.git("ls-remote", "origin")))

    def test_abort_and_wrong_branch(self):
        self.assert_refused("n\n")
        self.assert_refused("")
        self.git("checkout", "-qb", "other")
        self.assert_refused()

    def test_unrelated_staged_changes(self):
        (self.repo / "other").write_text("unrelated")
        self.git("add", "other")
        self.assert_refused()

    def test_dirty_and_drifted_files(self):
        manifest = self.repo / FILES[1]
        manifest.write_text(manifest.read_text() + "\n")
        self.assert_refused()
        manifest.write_text('{"version": "10.20.30"}\n')
        self.command("make", "version-check", success=False)
        self.assert_refused()

    def test_existing_local_or_remote_tag(self):
        major, minor, patch = map(int, self.command("make", "version").split("."))
        tag = f"v{major}.{minor}.{patch + 1}"
        self.git("--git-dir=../origin", "tag", tag)
        self.assert_refused()
        self.git("tag", tag)
        self.assert_refused()

    def test_out_of_sync_main(self):
        self.git("commit", "--allow-empty", "-qm", "unpublished work")
        self.start = self.git("rev-parse", "HEAD")
        self.assert_refused()

    def test_invalid_version(self):
        for value in ["1.2", "1.2.3-beta", "01.2.3", "1.2.3\n9.9.9"]:
            (self.repo / "VERSION").write_text(value + "\n")
            self.assertIn("VERSION must", self.command("make", "version-check", success=False))

    def test_rejected_tag_push_keeps_remote_main_unchanged(self):
        hook = self.repo.parent / "origin/hooks/update"
        hook.parent.mkdir(exist_ok=True)
        hook.write_text('#!/bin/sh\ncase "$1" in refs/tags/*) exit 1;; esac\n')
        hook.chmod(0o755)
        self.command("make", "version-patch", answer="y\n", success=False)
        self.assertNotEqual(self.start, self.git("rev-parse", "HEAD"))
        self.assertEqual(self.start, self.git("--git-dir=../origin", "rev-parse", "main"))
        self.assertFalse(self.git("--git-dir=../origin", "tag"))


if __name__ == "__main__":
    unittest.main()

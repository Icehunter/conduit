import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import scan


class Scanner(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.path = Path(temp.name) / "one.jsonl"

    def test_continuation(self):
        rows = [
            {"type": "user", "message": {"content": "imported"}},
            {"type": "compact_boundary", "tailLen": 1},
        ]
        for content in [
            "summary",
            "copied",
            '<file_content path="binary">PGDMP\x00</file_content>',
            "new",
            "new",
            [{"type": "tool_result", "text": "private"}],
            "arc_" + "a" * 24,
        ]:
            rows.append(
                {"type": "message", "message": {"role": "user", "content": content}}
            )
        self.path.write_text("".join(json.dumps(x) + "\n" for x in rows))
        self.assertEqual(
            [t["text"] for t in scan.merge([self.path] * 2, True)],
            ["new", "new", "[redacted]"],
        )
        self.assertEqual(len(list(scan.visible(self.path))), 4)

    def test_partial_line(self):
        self.path.write_text('{"type":"message"')
        with self.assertRaises(ValueError):
            list(scan.visible(self.path))

    def test_bank(self):
        root = self.path.parent
        repo = root / "one.project"
        repo.mkdir()
        (repo / "sub_dir").mkdir()
        with patch.object(scan, "Path", wraps=Path) as ctor:
            ctor.side_effect = lambda p: root if p == "/" else Path(p)
            with patch.object(
                scan, "bank", return_value="coding-agent::one.project"
            ) as bank:
                scan.resolve(scan.slug(repo / "sub_dir"), {"aliases": {}})
                bank.assert_called_once_with((repo / "sub_dir").resolve())

    def test_sync_checkpoint_and_continuation(self):
        import gzip
        import hashlib
        import uuid

        root = self.path.parent
        folder = root / "project"
        folder.mkdir()
        (root / "config.json").write_text(
            json.dumps({"aliases": {"project": "coding-agent::repo"}})
        )
        sid = str(uuid.uuid4())
        log = folder / (sid + ".jsonl")
        sent = []

        def mock_rack(path, body=None):
            if path == "index":
                return [["key", 123, "projects/old/" + log.name, 0]]
            self.assertEqual(path, "conduit-memory")
            raw = gzip.decompress(body)
            sent.append(json.loads(raw))
            return int(hashlib.sha256(raw).hexdigest()[:15], 16)

        with patch.multiple(scan, ROOT=root, BASE=root, rack=mock_rack):
            log.write_text('{"type":"user","message":{"content":"import"}}\n')
            scan.sync()
            self.assertEqual(sent, [])
            for role, provider in [
                ("user", "openai-compatible"),
                ("assistant", "anthropic"),
            ]:
                with log.open("a") as stream:
                    print(
                        json.dumps(
                            {
                                "type": "message",
                                "providerKind": provider,
                                "message": {"role": role, "content": "visible text"},
                            }
                        ),
                        file=stream,
                    )
                self.assertEqual(scan.sync(), 0)
                self.assertEqual(scan.sync(), 0)
            self.assertEqual([len(c["turns"]) for c in sent], [1, 2])
            self.assertEqual({c["bank"] for c in sent}, {"coding-agent::repo"})
            self.assertNotIn("visible text", (root / "checkpoint.json").read_text())

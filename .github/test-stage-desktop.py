"""Exercise release staging in a temporary checkout without publishing."""

import hashlib
import plistlib
import shutil
import struct
import subprocess
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path


class Staging(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        root = Path(tmp.name)
        self.source = root / "downloads"
        self.dest = root / "staged"
        self.script = root / ".github/stage-desktop.py"
        self.script.parent.mkdir()
        shutil.copyfile(Path(__file__).with_name(self.script.name), self.script)
        (root / "VERSION").write_text("1.2.3\n")
        for arch in ("arm64", "x64"):
            deb_arch = "amd64" if arch == "x64" else arch
            self.package("Linux", arch, f"Conduit Code_1.2.3_{deb_arch}.deb")
            self.package("Windows", arch, f"Conduit Code_1.2.3_{arch}-setup.exe")
            self.mac(arch)

    def package(self, system, arch, filename):
        folder = self.source / f"Conduit-Code-{system}-{arch}"
        folder.mkdir(parents=True, exist_ok=True)
        package = folder / filename
        package.write_bytes(filename.encode())
        self.checksum(package)
        return package

    def checksum(self, package):
        digest = hashlib.sha256(package.read_bytes()).hexdigest()
        (package.parent / "SHA256SUMS").write_text(f"{digest}  {package.name}\n")

    def mac(self, arch, version="1.2.3", cpu=None):
        package = self.package("macOS", arch, "Conduit-Code.zip")
        with zipfile.ZipFile(package, "w") as z:
            prefix = "Conduit Code.app/Contents/"
            z.writestr(prefix + "Info.plist", plistlib.dumps({
                "CFBundleShortVersionString": version, "CFBundleVersion": version,
            }))
            cpu = cpu or {"arm64": 0x100000C, "x64": 0x1000007}[arch]
            for binary in ("conduit", "conduit-code"):
                z.writestr(prefix + "MacOS/" + binary, struct.pack("<II", 0xFEEDFACF, cpu))
        self.checksum(package)

    def stage(self, success=False):
        result = subprocess.run([sys.executable, self.script, self.source, self.dest],
                                capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, success, result.stderr)
        if not success:
            self.assertFalse(self.dest.exists())

    def test_combined_manifest(self):
        self.stage(success=True)
        names = {f"Conduit-Code_1.2.3_{system}_{arch}.{ext}"
                 for system, ext in (("linux", "deb"), ("macos", "zip"), ("windows", "exe"))
                 for arch in ("arm64", "x64")}
        self.assertEqual({p.name for p in self.dest.iterdir()}, names | {"desktop-checksums.txt"})
        expected = [hashlib.sha256((self.dest / name).read_bytes()).hexdigest() + "  " + name
                    for name in sorted(names)]
        self.assertEqual((self.dest / "desktop-checksums.txt").read_text().splitlines(), expected)

    def test_missing_target(self):
        (self.source / "Conduit-Code-Linux-x64").rename(self.dest.parent / "outside")
        self.stage()

    def test_extra_target(self):
        (self.source / "Conduit-Code-Linux-ia32").mkdir()
        self.stage()

    def test_extra_file(self):
        (self.source / "Conduit-Code-Windows-arm64/surprise.exe").touch()
        self.stage()

    def test_symlink(self):
        package = next(self.source.glob("*/*.deb"))
        external = package.rename(self.dest.parent / "external.deb")
        package.symlink_to(external)
        self.stage()

    def test_preserves_existing_output(self):
        self.dest.mkdir()
        previous = self.dest / "previous.zip"
        previous.write_bytes(b"old")
        with self.assertRaises(subprocess.CalledProcessError):
            subprocess.run([sys.executable, self.script, self.source, self.dest],
                           capture_output=True, check=True)
        self.assertEqual(list(self.dest.iterdir()), [previous])
        self.assertEqual(previous.read_bytes(), b"old")

    def test_corrupt_package(self):
        next(self.source.glob("*/*.exe")).write_bytes(b"corrupt")
        self.stage()

    def test_checksum_traversal(self):
        sums = self.source / "Conduit-Code-macOS-x64/SHA256SUMS"
        sums.write_text(sums.read_text().replace("  ", "  ../"))
        self.stage()

    def test_wrong_version(self):
        for ext in ("exe", "deb"):
            with self.subTest(ext=ext):
                original = next(self.source.glob("*/*." + ext))
                changed = original.rename(original.with_name(original.name.replace("1.2.3", "1.2.4")))
                self.checksum(changed)
                self.stage()
                self.checksum(changed.rename(original))

    def test_wrong_mac_version(self):
        self.mac("arm64", version="0.1.0")
        self.stage()

    def test_swapped_mac_zip(self):
        self.mac("arm64", cpu=0x1000007)
        self.stage()


if __name__ == "__main__":
    unittest.main()

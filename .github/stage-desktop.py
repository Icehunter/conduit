"""Check the six native desktop artifacts and give them unique release names."""

import argparse
import hashlib
import plistlib
import re
import shutil
import struct
import tempfile
import zipfile
from pathlib import Path


def check_macos(package, version, arch):
    # Both Mac artifacts have the same inner filename. Check the actual bundle.
    prefix = "Conduit Code.app/Contents/"
    with zipfile.ZipFile(package) as archive:
        info = plistlib.loads(archive.read(prefix + "Info.plist"))
        for key in ("CFBundleShortVersionString", "CFBundleVersion"):
            if info.get(key) != version:
                raise SystemExit(f"{package}: expected {key} {version}")
        cpu = {"x64": 0x1000007, "arm64": 0x100000C}[arch]
        for name in ("conduit-code", "conduit"):
            with archive.open(prefix + "MacOS/" + name) as binary:
                if binary.read(8) != struct.pack("<II", 0xFEEDFACF, cpu):
                    raise SystemExit(f"{package}: expected {arch} Mach-O for {name}")


def stage(source, dest):
    version = (Path(__file__).resolve().parents[1] / "VERSION").read_text().strip()
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        raise SystemExit("Invalid VERSION")
    targets = {f"Conduit-Code-{system}-{arch}": (system, arch)
               for system in ("Linux", "Windows", "macOS") for arch in ("arm64", "x64")}
    unexpected = {p.name for p in source.iterdir()} ^ targets.keys()
    if unexpected:
        raise SystemExit(f"Missing or unexpected desktop targets: {sorted(unexpected)}")
    if dest.is_symlink() or (dest.exists() and any(dest.iterdir())):
        raise SystemExit(f"Expected an empty output directory: {dest}")

    dest.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=dest.parent) as temp:
        output = Path(temp) / "desktop"
        output.mkdir()
        manifest = {}
        for target, (system, arch) in targets.items():
            folder = source / target
            deb_arch = "amd64" if arch == "x64" else arch
            filename = {
                "Linux": f"Conduit Code_{version}_{deb_arch}.deb",
                "Windows": f"Conduit Code_{version}_{arch}-setup.exe",
                "macOS": "Conduit-Code.zip",
            }[system]
            package = folder / filename
            sums = folder / "SHA256SUMS"
            if (folder.is_symlink() or not folder.is_dir() or set(folder.iterdir()) != {package, sums}
                    or any(p.is_symlink() or not p.is_file() for p in (package, sums))):
                raise SystemExit(f"Expected only {filename} and SHA256SUMS in {folder}")

            name = f"Conduit-Code_{version}_{system.lower()}_{arch}{package.suffix}"
            staged = output / name
            shutil.copyfile(package, staged)
            digest = hashlib.sha256()
            with staged.open("rb") as file:
                for chunk in iter(lambda: file.read(1024 * 1024), b""):
                    digest.update(chunk)
            # Never interpret artifact-controlled paths as checksum inputs.
            if not staged.stat().st_size or sums.read_text() != f"{digest.hexdigest()}  {filename}\n":
                raise SystemExit(f"Empty package or checksum mismatch in {target}")
            if system == "macOS":
                check_macos(staged, version, arch)
            manifest[name] = digest.hexdigest()
        (output / "desktop-checksums.txt").write_text(
            "".join(f"{manifest[name]}  {name}\n" for name in sorted(manifest)))
        output.replace(dest)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("input", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    stage(args.input, args.output)

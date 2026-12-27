"""Install the macOS watcher after configuring the authenticated rack tunnel."""

import os
import plistlib
import shutil
import subprocess
import sys
from pathlib import Path

from scan import BASE

source = Path(__file__).resolve().parent
label = "com.conduit.shared-memory"
domain = f"gui/{os.getuid()}"
plist = Path.home() / "Library/LaunchAgents" / f"{label}.plist"
BASE.mkdir(mode=0o700, parents=True, exist_ok=True)
if not (BASE / "config.json").exists():
    (BASE / "config.json").write_text('{"aliases":{}}')
shutil.copyfile(source / "scan.py", BASE / "scan.py")
skill = Path.home() / ".conduit/skills/shared-memory"
skill.mkdir(parents=True, exist_ok=True)
shutil.copyfile(source / "shared-memory.md", skill / "SKILL.md")
plist.parent.mkdir(parents=True, exist_ok=True)
plist.write_bytes(
    plistlib.dumps(
        {
            "Label": label,
            "RunAtLoad": True,
            "StartInterval": 30,
            "ProcessType": "Background",
            "ProgramArguments": [sys.executable, "-B", str(BASE / "scan.py"), "--sync"],
            "StandardOutPath": str(BASE / "sync.log"),
            "StandardErrorPath": str(BASE / "sync.log"),
        }
    )
)
subprocess.run(
    ["launchctl", "bootout", domain + "/" + label],
    check=False,
    stderr=subprocess.DEVNULL,
)
subprocess.run(["launchctl", "bootstrap", domain, str(plist)], check=True)

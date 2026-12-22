"""Copy desktop bundles and write SHA-256 checksums for CI."""
from hashlib import sha256
import os
from pathlib import Path
import shutil
import sys

root = Path(os.environ.get("BUNDLE_ROOT", "desktop/target/release/bundle"))
destination = Path("release-artifacts")
destination.mkdir(exist_ok=True)
extensions = {".dmg", ".appimage", ".deb", ".msi", ".exe"}
files = sorted(p for p in root.rglob("*") if p.is_file() and p.suffix.lower() in extensions)
if not files:
    sys.exit("no desktop bundles found")
lines = []
documents = [(Path("LICENSE"), "LICENSE"),
             (Path("client/assets/cards/ATTRIBUTION.md"), "CARDS-ATTRIBUTION.md")]
for source, name in [(path, path.name) for path in files] + documents:
    target = destination / name
    if target.exists():
        sys.exit(f"ambiguous artifact name: {name}")
    shutil.copy2(source, target)
    lines.append(f"{sha256(target.read_bytes()).hexdigest()}  {target.name}\n")
(destination / "SHA256SUMS.txt").write_text("".join(lines), encoding="utf-8")

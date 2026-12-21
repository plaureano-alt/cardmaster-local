"""Check the exported tree's structural contract."""
from pathlib import Path
import os
import re
import sys

PACKAGES = {"bridge", "gamestage", "hub", "king", "live", "plugin", "protocol", "sueca", "ws"}
REQUIRED = ("local-features.mjs", "index.html", "icon.svg", "styles.css")
MARKER = "-".join(("online", "only")) + ":"
BLOCKED_PREFIXES = ("on" + "line-", "ac" + "counts", "account" + "-panel",
                    "bot-key" + "-manager", "endgame" + "-share", "rat" + "ing",
                    "storage" + "-status", "local" + "-fixture")
TEXT_EXTENSIONS = {".go", ".mjs", ".html", ".css", ".json"}


def verify(root):
    server = root / "server"
    client = root / "client"
    for path in (server, client):
        if path.is_symlink() or not path.is_dir():
            raise ValueError(f"invalid tree root: {path}")
    entries = list(server.iterdir())
    if {entry.name for entry in entries} != PACKAGES:
        raise ValueError("server package set differs from the allowed set")
    if any(entry.is_symlink() or not entry.is_dir() for entry in entries):
        raise ValueError("server entries must be ordinary directories")
    module_path = root / "go.mod"
    if module_path.is_symlink() or not module_path.is_file():
        raise ValueError("invalid go.mod")
    module = module_path.read_text(encoding="utf-8")
    if re.search(r"(?m)^\s*require(?:\s|\(|$)", module):
        raise ValueError("dependency directive in go.mod")
    for name in REQUIRED:
        path = client / name
        if path.is_symlink() or not path.is_file():
            raise ValueError(f"missing client file: {name}")
    for path in client.rglob("*"):
        if path.is_symlink():
            raise ValueError(f"linked client entry: {path}")
        name = path.name.lower()
        if (name == "fixtures" or name in {"test.mjs", "test-support.mjs", "run-suite-subset.mjs"}
                or name.endswith(".test.mjs") or (name.startswith("test-") and name.endswith(".mjs"))
                or ("re" + "play") in name or name.startswith(BLOCKED_PREFIXES)):
            raise ValueError(f"excluded client entry: {path}")

    ignored = {Path(".git"), Path("desktop/target"), Path("desktop/binaries"),
               Path("desktop/icons/generated"), Path("desktop/gen")}

    def fail_walk(exc):
        raise exc

    for directory, dirs, files in os.walk(root, onerror=fail_walk, followlinks=False):
        base = Path(directory)
        dirs[:] = [name for name in dirs if (base / name).relative_to(root) not in ignored]
        for name in files:
            path = base / name
            if path.relative_to(root) == Path(".github/policy_test.py"):
                continue
            if path.suffix.lower() in TEXT_EXTENSIONS:
                if path.is_symlink():
                    raise ValueError(f"linked text file: {path}")
                if MARKER in path.read_text(encoding="utf-8").lower():
                    raise ValueError(f"unremoved marker in {path.relative_to(root)}")


if __name__ == "__main__":
    try:
        verify((Path(sys.argv[1]) if len(sys.argv) > 1 else Path.cwd()).resolve())
    except (OSError, ValueError) as exc:
        print(f"policy check failed: {exc}", file=sys.stderr)
        sys.exit(1)

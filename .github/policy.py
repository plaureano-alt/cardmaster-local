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
MARKER_EXTENSIONS = {".go", ".mjs", ".html", ".css", ".json", ".svg",
                     ".kt", ".kts", ".xml", ".properties", ".swift",
                     ".plist", ".entitlements", ".pbxproj", ".yml", ".yaml", ".sh"}
ROOT_DIRECTORIES = {".git", ".github", "client", "cmd", "desktop", "localengine",
                    "locales", "mobile", "server"}

# Keep these rules in sync with scripts/export-local.py in the source repository.
FORBIDDEN_TOKENS = (
    "passkey", "webauthn", "oauth", "/api/auth", "/bot-api", "bot-api", "bot_api",
    "BotAPI", "server/duplicate", "bridge_duplicate", "duplicateSession",
    "duplicateSets", "duplicate_", "duplicateCreate", "duplicateSheet",
    "duplicateGameOver", "server/corpus", "matchCorpus", "server/rating",
    "postgres", "redis", "challenge_create", "challenge_join",
    "challenge_created", "/api/replays", "server/store", "server/accounts",
    "maestro-bot", "bot-key-manager", "endgame-share", "whatsapp-challenge",
    "online-features", "online-shell", "account-panel", "accounts.mjs",
    "king-replay", "sueca-replay", "bridge-replay", "replay-list",
    "replay-share", "replayclock", "replaytimers", "rating.mjs", "storage-status",
    "online-only:", "duplicate", "whatsapp-invite", "whatsappInviteURL",
    "whatsappShareHref", "wa.me",
)
SCAN_EXTENSIONS = frozenset({
    ".go", ".rs", ".mjs", ".html", ".css", ".json", ".webmanifest", ".svg",
    ".kt", ".kts", ".xml", ".properties", ".swift", ".plist", ".entitlements",
    ".pbxproj", ".yml", ".yaml", ".sh",
})
REDIS_TOKEN = re.compile(r"\bredis\b", re.IGNORECASE)
DUPLICATE_TOKEN = re.compile(r"\bduplicate\b", re.IGNORECASE)
ALLOWED_DUPLICATE_LINES = {
    (Path("server/king/bot_astra.go"), 203): 'return nil, 0, fmt.Errorf("duplicate %s", c)',
    (Path("server/king/bot_astra_test.go"), 180): '"duplicate in hand":  func(v, l object) { h := v["hand"].([]any); h[0] = h[1] },',
    (Path("server/king/bot_astra_test.go"), 181): '"duplicate across tricks": func(v, l object) {',
    (Path("server/king/orla_auction.go"), 86): 'return nil, fmt.Errorf("bot_orla: auction: invalid or duplicate voice")',
    (Path("server/king/orla_belief_test.go"), 32): 't.Fatalf("duplicate rank %d", k)',
    (Path("server/king/orla_declaration.go"), 126): 'return nil, fmt.Errorf("bot_orla: declaration: illegal or duplicate payload")',
    (Path("server/sueca/astrs_view.go"), 128): 'return fail("hand", "invalid or duplicate card")',
    (Path("server/sueca/astrs_view.go"), 262): 'return fail("legal", "invalid or duplicate card")',
    (Path("server/sueca/astrs_view_test.go"), 53): 't.Fatal("invalid deal capacities or duplicate card")',
    (Path("server/sueca/astrs_view_test.go"), 174): 'for _, field := range []string{"lead", "winner", "seat", "duplicate"} {',
    (Path("server/sueca/astrs_view_test.go"), 185): 'case "duplicate":',
    (Path("server/sueca/astrs_view_test.go"), 272): 't.Fatal("duplicate")',
    (Path("server/sueca/bot_botgpt.go"), 134): 'return state, fmt.Errorf("bot_gpts: duplicate visible card %s", play.Card.String())',
    (Path("server/sueca/bot_botgpt.go"), 175): 'return state, fmt.Errorf("bot_gpts: duplicate visible card %s", card.String())',
    (Path("server/sueca/deal_choice_test.go"), 31): 't.Fatalf("duplicate card %s", card)',
    (Path("server/sueca/sueca.go"), 423): 'return fmt.Errorf("duplicate card %s", key)',
    (Path("server/sueca/sueca_test.go"), 17): 't.Fatalf("duplicate card %s", c.String())',
    (Path("server/bridge/bot_almirante.go"), 51): 'return h, fmt.Errorf("duplicate %s in visible hand", c)',
    (Path("server/bridge/bot_astrb_test.go"), 221): 't.Fatal("duplicate or show-out violated")',
    (Path("server/bridge/bot_timoneiro.go"), 96): 'return h, fmt.Errorf("duplicate card %s", code)',
    (Path("server/bridge/bridge_test.go"), 65): 't.Fatalf("board %d: bad/duplicate card %v", bi, c)',
    (Path("server/bridge/claim.go"), 274): 'owner = 100 + rank // a card on the table is never a duplicate',
    (Path("server/bridge/conventions_integration_test.go"), 164): 't.Fatal("duplicate sampled card")',
    (Path("server/hub/distinct_bots_test.go"), 34): 't.Fatalf("%s accepted duplicate tier %s on seat 2", game, pool[0])',
    (Path("server/hub/distinct_bots_test.go"), 58): 't.Fatal("duplicate plan tiers accepted")',
    (Path("server/hub/hub_test.go"), 161): 't.Errorf("duplicate code %s", room.Code)',
    (Path("server/hub/king_active_tiers_test.go"), 36): 't.Fatal("duplicate tier accepted")',
    (Path("server/hub/roster_test.go"), 108): 't.Fatalf("dropped/duplicate lifecycle event: %+v", listener.rooms)',
    (Path("server/live/bots_test.go"), 356): "// provider plus one bot, keyed by mode, replacing the four near-duplicate",
    (Path("server/live/bridge_live_test.go"), 532): "if err := s.SendScoresheet(); err != nil { // duplicate delivery",
    (Path("server/live/observer_lifecycle_test.go"), 131): "// A following frame also detects a duplicate final roster/rescue frame.",
}


def verify(root):
    for entry in root.iterdir():
        if entry.is_dir() and entry.name not in ROOT_DIRECTORIES:
            raise ValueError(f"unlisted root directory: {entry.name}")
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
                or ".test." in name or name.startswith("test-")
                or ("re" + "play") in name or name.startswith(BLOCKED_PREFIXES)):
            raise ValueError(f"excluded client entry: {path}")

    ignored = {Path(".git"), Path("desktop/target"), Path("desktop/binaries"),
               Path("desktop/icons/generated"), Path("desktop/gen"),
               Path("mobile/android/.gradle"), Path("mobile/apple/build"),
               Path("mobile/apple/.build"), Path("mobile/apple/DerivedData"),
               Path("mobile/apple/Frameworks/Applebind.xcframework")}

    def fail_walk(exc):
        raise exc

    def scan_forbidden(path):
        relative = path.relative_to(root)
        if path.name.lower().startswith(".env"):
            raise ValueError(f"environment file: {relative}")
        if path.is_symlink():
            raise ValueError(f"linked entry: {relative}")
        text = str(relative).lower()
        duplicate_text = text
        if (path.is_file() and path.suffix.lower() in SCAN_EXTENSIONS
                and relative not in {Path(".github/policy.py"), Path(".github/policy_test.py")}):
            content = path.read_text(encoding="utf-8")
            text += "\n" + content.lower()
            duplicate_text += "\n" + "\n".join(
                line for number, line in enumerate(content.splitlines(), 1)
                if line.strip() != ALLOWED_DUPLICATE_LINES.get((relative, number))
            )
        for token in FORBIDDEN_TOKENS:
            found = (REDIS_TOKEN.search(text) if token == "redis" else
                     DUPLICATE_TOKEN.search(duplicate_text) if token == "duplicate" else
                     token.lower() in text)
            if found:
                raise ValueError(f"forbidden token {token!r} in {relative}")

    for directory, dirs, files in os.walk(root, onerror=fail_walk, followlinks=False):
        base = Path(directory)
        for name in dirs:
            path = base / name
            if name.lower().startswith(".env"):
                raise ValueError(f"environment file: {path.relative_to(root)}")
            if path.relative_to(root) != Path(".git") and path.is_symlink():
                raise ValueError(f"linked directory: {path}")
        dirs[:] = [name for name in dirs
                   if (base / name).relative_to(root) not in ignored
                   and not (base.relative_to(root).parts[:2] == ("mobile", "android")
                             and name == "build")]
        for name in dirs:
            scan_forbidden(base / name)
        for name in files:
            path = base / name
            relative = path.relative_to(root)
            scan_forbidden(path)
            if relative == Path(".github/policy_test.py"):
                continue
            mobile = relative.parts[0] == "mobile"
            if ((relative.parent == Path("mobile/android/app/libs") and path.suffix.lower() == ".aar")
                    or (relative.parent == Path("mobile/android/gradle/wrapper")
                        and path.suffix.lower() == ".jar")):
                continue
            if mobile or path.suffix.lower() in MARKER_EXTENSIONS:
                if path.is_symlink():
                    raise ValueError(f"linked text file: {path}")
                data = path.read_bytes()
                if mobile and b"\0" in data:
                    continue
                try:
                    text = data.decode("utf-8")
                except UnicodeDecodeError:
                    if mobile:
                        continue
                    raise
                if MARKER in text.lower():
                    raise ValueError(f"unremoved marker in {path.relative_to(root)}")


if __name__ == "__main__":
    try:
        verify((Path(sys.argv[1]) if len(sys.argv) > 1 else Path.cwd()).resolve())
    except (OSError, ValueError) as exc:
        print(f"policy check failed: {exc}", file=sys.stderr)
        sys.exit(1)

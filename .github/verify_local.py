#!/usr/bin/env python3
"""Check shipped source against the local export policy."""

from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parent.parent
TOKENS = (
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
    "online-only:", "duplicate",
)
ALLOWED = {
    ("server/king/bot_astra.go", 203): 'return nil, 0, fmt.Errorf("duplicate %s", c)',
    ("server/king/bot_astra_test.go", 180): '"duplicate in hand":  func(v, l object) { h := v["hand"].([]any); h[0] = h[1] },',
    ("server/king/bot_astra_test.go", 181): '"duplicate across tricks": func(v, l object) {',
    ("server/king/orla_auction.go", 86): 'return nil, fmt.Errorf("bot_orla: auction: invalid or duplicate voice")',
    ("server/king/orla_belief_test.go", 32): 't.Fatalf("duplicate rank %d", k)',
    ("server/king/orla_declaration.go", 126): 'return nil, fmt.Errorf("bot_orla: declaration: illegal or duplicate payload")',
    ("server/sueca/astrs_view.go", 128): 'return fail("hand", "invalid or duplicate card")',
    ("server/sueca/astrs_view.go", 262): 'return fail("legal", "invalid or duplicate card")',
    ("server/sueca/astrs_view_test.go", 53): 't.Fatal("invalid deal capacities or duplicate card")',
    ("server/sueca/astrs_view_test.go", 174): 'for _, field := range []string{"lead", "winner", "seat", "duplicate"} {',
    ("server/sueca/astrs_view_test.go", 185): 'case "duplicate":',
    ("server/sueca/astrs_view_test.go", 272): 't.Fatal("duplicate")',
    ("server/sueca/bot_botgpt.go", 134): 'return state, fmt.Errorf("bot_gpts: duplicate visible card %s", play.Card.String())',
    ("server/sueca/bot_botgpt.go", 175): 'return state, fmt.Errorf("bot_gpts: duplicate visible card %s", card.String())',
    ("server/sueca/deal_choice_test.go", 31): 't.Fatalf("duplicate card %s", card)',
    ("server/sueca/sueca.go", 423): 'return fmt.Errorf("duplicate card %s", key)',
    ("server/sueca/sueca_test.go", 17): 't.Fatalf("duplicate card %s", c.String())',
    ("server/bridge/bot_almirante.go", 51): 'return h, fmt.Errorf("duplicate %s in visible hand", c)',
    ("server/bridge/bot_astrb_test.go", 221): 't.Fatal("duplicate or show-out violated")',
    ("server/bridge/bot_timoneiro.go", 96): 'return h, fmt.Errorf("duplicate card %s", code)',
    ("server/bridge/bridge_test.go", 65): 't.Fatalf("board %d: bad/duplicate card %v", bi, c)',
    ("server/bridge/claim.go", 274): 'owner = 100 + rank // a card on the table is never a duplicate',
    ("server/bridge/conventions_integration_test.go", 164): 't.Fatal("duplicate sampled card")',
    ("server/hub/distinct_bots_test.go", 34): 't.Fatalf("%s accepted duplicate tier %s on seat 2", game, pool[0])',
    ("server/hub/distinct_bots_test.go", 58): 't.Fatal("duplicate plan tiers accepted")',
    ("server/hub/hub_test.go", 161): 't.Errorf("duplicate code %s", room.Code)',
    ("server/hub/king_active_tiers_test.go", 36): 't.Fatal("duplicate tier accepted")',
    ("server/hub/roster_test.go", 108): 't.Fatalf("dropped/duplicate lifecycle event: %+v", listener.rooms)',
    ("server/live/bots_test.go", 356): "// provider plus one bot, keyed by mode, replacing the four near-duplicate",
    ("server/live/bridge_live_test.go", 532): "if err := s.SendScoresheet(); err != nil { // duplicate delivery",
    ("server/live/observer_lifecycle_test.go", 131): "// A following frame also detects a duplicate final roster/rescue frame.",
}
EXTENSIONS = {".go", ".rs", ".yml", ".mjs", ".html", ".css", ".json", ".webmanifest"}
SKIP = {Path(".git"), Path("desktop/target"), Path("desktop/binaries"),
        Path("desktop/icons/generated"), Path("desktop/gen")}

def scan(root):
    findings = []
    for path in sorted(root.rglob("*")):
        rel = path.relative_to(root)
        if any(rel == skipped or skipped in rel.parents for skipped in SKIP):
            continue
        text = str(rel).lower()
        distinct_text = text
        if path.is_symlink():
            findings.append((rel, "symlink"))
        elif path.is_file() and path.suffix.lower() in EXTENSIONS:
            content = path.read_text(encoding="utf-8")
            text += "\n" + content.lower()
            distinct_text += "\n" + "\n".join(
                line for number, line in enumerate(content.splitlines(), 1)
                if line.strip() != ALLOWED.get((rel.as_posix(), number))
            )
        for token in TOKENS:
            found = (re.search(r"\bredis\b", text, re.I) if token == "redis" else
                     re.search(r"\bduplicate\b", distinct_text, re.I) if token == "duplicate" else
                     token.lower() in text)
            if found:
                findings.append((rel, token))
    return findings

if __name__ == "__main__":
    result = scan(ROOT)
    for path, token in result:
        print(f"{path}: {token}")
    sys.exit(bool(result))

// Package plugin defines the optional bot-factory contract for game plugins.
//
// A plugin may implement BotProvider to supply deterministic heuristic bots
// for automated play.  The contract is separate from GamePlugin so that
// conformance replay (replay-only plugins) need not implement bot logic.
package plugin

import "fmt"

// BotPlayer is a single bot instance that decides moves from public view + legal
// moves only.  It is deterministic for a given seed and must never see hidden
// information (other seats' hands).
type BotPlayer interface {
	// Decide returns the bot's move from the public view and legal codes.
	// The view is JSON-safe (map[string]any, []any, string, float64, bool, nil).
	// The legal block is the same shape as the protocol's state.legal: exactly
	// one of bid (list of ladder codes), pass (bool), play (list of card codes).
	// The returned move is one of {"bid":"2+"}, {"pass":true}, {"play":"5H"}.
	Decide(view any, legal any) (move map[string]any, err error)
}

// BotProvider supplies bot instances for a game family.
type BotProvider interface {
	// NewBot returns a new bot player for the given tier and seed.
	// Unknown tier -> error.  Deterministic for a given seed.
	NewBot(tier string, seed int64) (BotPlayer, error)
}

// ErrUnknownTier is returned when a tier is not supported.
var ErrUnknownTier = fmt.Errorf("unknown bot tier")

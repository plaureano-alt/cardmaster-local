package king

import (
	"fmt"
	"sync"
)

// orlaPlayer owns search scratch; decisions do not advance a random stream.
type orlaPlayer struct {
	mu     sync.Mutex
	search orlaSearch
}

func (b *orlaPlayer) Decide(view, legal any) (map[string]any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	v, ok := view.(map[string]any)
	if !ok {
		return nil, errInvalidView
	}
	l, ok := legal.(map[string]any)
	if !ok {
		return nil, errInvalidLegal
	}
	switch v["phase"] {
	case "playing":
		o, err := readOrla(view, legal)
		if err != nil {
			return nil, err
		}
		card, err := b.search.play(&o)
		if err != nil {
			return nil, err
		}
		return map[string]any{"play": card.String()}, nil
	case "declaration":
		return orlaDeclaration(v, l)
	case "auction":
		return orlaAuction(v, l, b.search.seed)
	default:
		return nil, fmt.Errorf("bot_orla: %w", errUnknownPhase)
	}
}

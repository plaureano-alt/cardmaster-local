package king

import (
	"encoding/json"
	"fmt"
)

// declarationInputs parses evidence only; it never chooses an answer for a bot.
func declarationInputs(v, l map[string]any) ([]Card, []map[string]any, error) {
	raw, ok := v["hand"].([]any)
	if !ok || len(raw) != 13 {
		return nil, nil, fmt.Errorf("declaration: expected own 13-card hand")
	}
	hand := make([]Card, 0, 13)
	seen := map[Card]bool{}
	for _, item := range raw {
		token, ok := item.(string)
		if !ok {
			return nil, nil, fmt.Errorf("declaration: malformed hand")
		}
		c, err := ParseCard(token)
		if err != nil || seen[c] {
			return nil, nil, fmt.Errorf("declaration: invalid card %v", item)
		}
		seen[c] = true
		hand = append(hand, c)
	}
	rawMenu, ok := l["set_trump"].([]any)
	if !ok || len(rawMenu) == 0 {
		return nil, nil, fmt.Errorf("declaration: impossible menu")
	}
	menu := make([]map[string]any, 0, len(rawMenu))
	for _, item := range rawMenu {
		d, ok := item.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("declaration: malformed candidate")
		}
		trump, present := d["trump"]
		if !present {
			return nil, nil, fmt.Errorf("declaration: missing trump")
		}
		if trump == nil {
			if len(d) != 2 || (d["first_leader"] != "self" && d["first_leader"] != "left") {
				return nil, nil, fmt.Errorf("declaration: missing leader")
			}
		} else if len(d) != 1 || (trump != "C" && trump != "D" && trump != "H" && trump != "S") {
			return nil, nil, fmt.Errorf("declaration: illegal suit")
		}
		menu = append(menu, d)
	}
	return hand, menu, nil
}

// h0 counts suit length, choosing no trump only with three aces and no long
// suit. It self-leads no trump to cash those aces. Ties follow the legal menu.
func (b *botPlayer) declareH0(v, l map[string]any) (map[string]any, error) {
	hand, menu, err := declarationInputs(v, l)
	if err != nil {
		return nil, err
	}
	lengths := map[string]int{}
	aces := 0
	longest := 0
	for _, c := range hand {
		lengths[string(c.Suit)]++
		if lengths[string(c.Suit)] > longest {
			longest = lengths[string(c.Suit)]
		}
		if c.Rank == Ace {
			aces++
		}
	}
	best, score := 0, -1000
	for i, d := range menu {
		s := -100
		if suit, ok := d["trump"].(string); ok {
			s = 10 * lengths[suit]
		} else {
			s = 10
			if aces >= 3 && longest <= 4 {
				s = 100
			}
			if d["first_leader"] == "self" {
				s++
			}
		}
		if s > score {
			best, score = i, s
		}
	}
	return map[string]any{"set_trump": menu[best]}, nil
}

// h1 values length plus top honours. Balanced hands with at least two aces
// prefer no trump; it self-leads with two aces, otherwise gives the left the lead.
// Only input parsing is shared with h0, not a contract-choice policy.
func (b *botPlayer) declareH1(v, l map[string]any) (map[string]any, error) {
	hand, menu, err := declarationInputs(v, l)
	if err != nil {
		return nil, err
	}
	lengths, power := map[string]int{}, map[string]int{}
	aces, longest := 0, 0
	for _, c := range hand {
		s := string(c.Suit)
		lengths[s]++
		power[s] += 3
		if c.Rank == Ace {
			aces++
			power[s] += 4
		}
		if c.Rank == King {
			power[s] += 2
		}
		if lengths[s] > longest {
			longest = lengths[s]
		}
	}
	best, score := 0, -1000
	for i, d := range menu {
		s := 0
		if suit, ok := d["trump"].(string); ok {
			s = power[suit]
		} else {
			s = 5 * aces
			if longest <= 4 && aces >= 2 {
				s += 20
			}
			if (aces >= 2) == (d["first_leader"] == "self") {
				s++
			}
		}
		if s > score {
			best, score = i, s
		}
	}
	return map[string]any{"set_trump": menu[best]}, nil
}

// Owner declaration (Gitea #86 G2/G3, Paulo 2026-11-24). When the beneficiado
// refuses a standing offer he declares the hand himself: a festa with a suit,
// a festa without trump (naming the opener) or nulos. The wire move is
// {"declare": {"mode": ..., "suit"?: ..., "opener"?: ...}}; none of these keys
// is shared with the older set_trump/auction_decision moves.
const (
	DeclareSuit    = "suit"
	DeclareNoTrump = "no_trump"
	DeclareNulos   = "nulos"
)

// OwnerDeclaration is the beneficiado's declaration after refusing an offer.
type OwnerDeclaration struct {
	Mode   string `json:"mode"`
	Suit   string `json:"suit,omitempty"`
	Opener string `json:"opener,omitempty"`
}

// UnmarshalJSON rejects unknown keys, so a legacy {"trump":..} payload can
// never be read as an owner declaration.
func (d *OwnerDeclaration) UnmarshalJSON(raw []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key := range fields {
		if key != "mode" && key != "suit" && key != "opener" {
			return fmt.Errorf("declare: campo desconhecido %q", key)
		}
	}
	type wire OwnerDeclaration
	var decoded wire
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	*d = OwnerDeclaration(decoded)
	return nil
}

// OwnerDeclarationMenu lists every complete legal payload. Nulos is absent
// once any 8+ was offered (the G3 gate reaches the declaration).
func OwnerDeclarationMenu(eightPlusOffered bool) []map[string]any {
	menu := []map[string]any{}
	for _, suit := range []string{"C", "D", "H", "S"} {
		menu = append(menu, map[string]any{"mode": DeclareSuit, "suit": suit})
	}
	for _, opener := range []string{"self", "left"} {
		menu = append(menu, map[string]any{"mode": DeclareNoTrump, "opener": opener})
	}
	if !eightPlusOffered {
		menu = append(menu, map[string]any{"mode": DeclareNulos})
	}
	return menu
}

// Validate checks the declaration against the auction it declares for. Nulos
// after an 8+ offer is a hard error, never a silent substitution.
func (d OwnerDeclaration) Validate(a *Auction) error {
	switch d.Mode {
	case DeclareSuit:
		if d.Opener != "" {
			return fmt.Errorf("declare: opener só é permitido sem trunfo")
		}
		switch Suit(d.Suit) {
		case Clubs, Diamonds, Hearts, Spades:
		default:
			return fmt.Errorf("declare: naipe inválido %q", d.Suit)
		}
	case DeclareNoTrump:
		if d.Suit != "" || (d.Opener != "self" && d.Opener != "left") {
			return fmt.Errorf("declare: sem trunfo exige opener self|left e nenhum naipe")
		}
	case DeclareNulos:
		if d.Suit != "" || d.Opener != "" {
			return fmt.Errorf("declare: nulos não leva naipe nem opener")
		}
		if a != nil && a.EightPlusOffered {
			return fmt.Errorf("declare: nulos é ilegal após 8+ oferecido")
		}
	default:
		return fmt.Errorf("declare: modo inválido %q", d.Mode)
	}
	return nil
}

// Trump converts a suit or no-trump declaration to the engine's set_trump
// payload. Nulos has none: it settles as the nulos retake.
func (d OwnerDeclaration) Trump() (TrumpDeclaration, error) {
	switch d.Mode {
	case DeclareSuit:
		suit := d.Suit
		return TrumpDeclaration{Trump: &suit}, nil
	case DeclareNoTrump:
		return TrumpDeclaration{FirstLeader: d.Opener}, nil
	}
	return TrumpDeclaration{}, fmt.Errorf("declare: %q não declara trunfo", d.Mode)
}

// declareOwner answers the {"declare": ...} menu with the tier's OWN positive
// reasoning (declareH0/H1/GPT/Astra) over the suit/no-trump entries, then
// prefers nulos when it is offered and the bid evaluation says it pays more
// than any positive contract (h0 never goes nulos). An unknown tier is a loud
// error: no silent default.
func (b *botPlayer) declareOwner(v, l map[string]any) (map[string]any, error) {
	rawMenu, ok := l["declare"].([]any)
	if !ok || len(rawMenu) == 0 {
		return nil, fmt.Errorf("declare: impossible menu")
	}
	positive := []any{}
	nulosOffered := false
	for _, item := range rawMenu {
		d, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("declare: malformed candidate")
		}
		switch d["mode"] {
		case DeclareSuit:
			positive = append(positive, map[string]any{"trump": d["suit"]})
		case DeclareNoTrump:
			positive = append(positive, map[string]any{"trump": nil, "first_leader": d["opener"]})
		case DeclareNulos:
			nulosOffered = true
		default:
			return nil, fmt.Errorf("declare: unknown mode %v", d["mode"])
		}
	}
	var pick func(v, l map[string]any) (map[string]any, error)
	switch b.tier {
	case botTierH0:
		pick = b.declareH0
	case botTierH1:
		pick = b.declareH1
	case botTierBotGPT:
		pick = b.declareBotGPT
	case botTierBotAstra:
		pick = b.declareAstra
	default:
		return nil, fmt.Errorf("declare: bot tier %q has no declaration implementation", b.tier)
	}
	hand, _, err := declarationInputs(v, map[string]any{"set_trump": positive})
	if err != nil {
		return nil, err
	}
	if nulosOffered && b.tier != botTierH0 {
		e := EvaluateBids(hand, DefaultBidPolicyWeights())
		up, down := -1e9, -1e9
		for _, c := range e.Candidates {
			if c.Contract == FestaDown {
				down = max(down, c.Take)
			} else {
				up = max(up, c.Take)
			}
		}
		if down > up {
			return map[string]any{"declare": map[string]any{"mode": DeclareNulos}}, nil
		}
	}
	chosen, err := pick(v, map[string]any{"set_trump": positive})
	if err != nil {
		return nil, err
	}
	d, ok := chosen["set_trump"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("declare: bot returned no declaration")
	}
	if suit, ok := d["trump"].(string); ok {
		return map[string]any{"declare": map[string]any{"mode": DeclareSuit, "suit": suit}}, nil
	}
	return map[string]any{"declare": map[string]any{"mode": DeclareNoTrump, "opener": d["first_leader"]}}, nil
}

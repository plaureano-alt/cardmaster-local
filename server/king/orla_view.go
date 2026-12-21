package king

import (
	"encoding/json"
	"fmt"
)

// orlaSpeech is one public auction action; it never contains private cards.
type orlaSpeech struct {
	Seat      *int   `json:"seat"`
	Bid       string `json:"bid"`
	Pass      bool   `json:"pass"`
	Curto     bool   `json:"curto"`
	Ultimatum bool   `json:"ultimatum"`
	Decision  string `json:"decision"`
}

// orlaObservation is built from the public view and the acting seat alone.
type orlaObservation struct {
	position    astraPosition
	legal       []Card
	handIndex   int
	priorTotals [4]int
	hasContext  bool
	speeches    []orlaSpeech
	owner       int
	standingBid string
	bidder      int // bidder on the standing offer, even if refused
	buyer       int // actual buyer from the award, or -1 for a free hand
	declarer    int // owner of a played positive award, or -1 for fixed hands
}

func readOrla(view, legal any) (orlaObservation, error) {
	var out orlaObservation
	fail := func(reason string) (orlaObservation, error) {
		return orlaObservation{}, fmt.Errorf("bot_orla: view: %s", reason)
	}
	v, ok := view.(map[string]any)
	if !ok {
		return fail("expected public view")
	}
	l, ok := legal.(map[string]any)
	if !ok || v["phase"] != "playing" {
		return fail("expected playing view and menu")
	}
	you, ok := astraInt(v["you"], 0, 3)
	_, dec := astraInt(v["declarer"], -1, -1)
	a, auction := v["auction"].(map[string]any)
	owner, validOwner := astraInt(a["dono"], 0, 3)
	pass, hasPass := l["pass"].(bool)
	bids, hasBids := l["bid"].([]any)
	if !ok || !dec || !auction || !validOwner || !hasPass || pass || !hasBids || len(bids) != 0 {
		return fail("invalid actor or menu")
	}
	hand, mask, err := astraCards(v["hand"])
	if err != nil || len(hand) == 0 {
		return fail("invalid hand")
	}
	if award, present := v["contract"].(map[string]any); present {
		kind, ok := award["kind"].(string)
		if !ok || (Contract(kind) != FestaUp && Contract(kind) != FestaDown && Contract(kind) != FestaNoTrump) {
			return fail("invalid award kind")
		}
	} else if kind, ok := v["contract"].(string); !ok || !IsNegativeContract(Contract(kind)) {
		return fail("fixed contract must be negative")
	}
	out.owner, out.bidder, out.buyer, out.declarer = owner, -1, -1, -1
	if award, ok := v["contract"].(map[string]any); ok {
		out.declarer, _ = astraInt(award["owner"], 0, 3)
		if buyer, valid := astraInt(award["buyer"], 0, 3); valid {
			out.buyer, out.bidder = buyer, buyer
		}
	}
	if bid, ok := a["current_bid"].(string); ok && bid != "" {
		if _, err := astraBid(bid); err != nil {
			return fail("invalid standing bid")
		}
		out.standingBid = bid
		if rawBidder, present := a["current_bidder"]; present && rawBidder != nil {
			bidder, valid := astraInt(rawBidder, 0, 3)
			if !valid || bidder == owner || out.buyer >= 0 && bidder != out.buyer {
				return fail("standing bidder conflicts with award")
			}
			out.bidder = bidder
		}
	}
	out.position = astraPosition{you: you, hand: hand, seen: mask}
	out.legal, err = out.position.readPlay(v, l, owner)
	if err != nil || len(out.legal) == 0 {
		return fail(fmt.Sprintf("invalid play: %v", err))
	}
	if award, present := v["contract"].(map[string]any); present && award["kind"] != string(out.position.contract) {
		return fail("award kind conflicts with bid or trump")
	}
	first, firstOK := astraInt(v["first_leader"], 0, 3)
	if !firstOK || first != out.position.first {
		return fail("invalid first leader")
	}
	if award, soldOrRetained := v["contract"].(map[string]any); soldOrRetained {
		awardOwner, _ := astraInt(award["owner"], 0, 3)
		if out.position.contract == FestaUp && first != (awardOwner+1)%4 {
			return fail("invalid suited opener")
		}
		if out.position.contract == FestaNoTrump && first != awardOwner && first != (awardOwner+1)%4 {
			return fail("invalid no-trump opener")
		}
	}
	var played uint64
	history := v["history"].([]any)
	for _, h := range history {
		plays := h.(map[string]any)["plays"].([]any)
		for _, p := range plays {
			card, _ := astraCard(p.(map[string]any)["card"])
			played |= astraBit(card)
		}
	}
	penalties := trickPenaltyMask(out.position.contract)
	if penalties != 0 && penalties&^played == 0 {
		return fail("hand already ended")
	}
	if err := out.readContext(v); err != nil {
		return fail(err.Error())
	}
	return out, nil
}

// readContext validates the same optional public match prefix in every phase.
func (o *orlaObservation) readContext(v map[string]any) error {
	raw, present := v["king_context_v1"]
	if !present {
		return nil
	}
	// Accept both in-process arrays and their JSON-round-tripped forms.
	data, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("invalid context")
	}
	var ctx struct {
		HandIndex   *int         `json:"hand_index"`
		PriorTotals []int        `json:"prior_totals"`
		Speeches    []orlaSpeech `json:"speeches"`
	}
	if json.Unmarshal(data, &ctx) != nil || ctx.HandIndex == nil || *ctx.HandIndex < 0 || *ctx.HandIndex > 9 || len(ctx.PriorTotals) != 4 || ctx.Speeches == nil {
		return fmt.Errorf("invalid context")
	}
	for _, speech := range ctx.Speeches {
		if speech.Seat == nil || *speech.Seat < 0 || *speech.Seat > 3 {
			return fmt.Errorf("invalid context speech")
		}
		actions := 0
		if speech.Bid != "" {
			if _, err := astraBid(speech.Bid); err != nil || *speech.Seat == o.owner {
				return fmt.Errorf("invalid context bid")
			}
			actions++
		}
		if speech.Pass {
			if *speech.Seat == o.owner {
				return fmt.Errorf("owner bidder pass")
			}
			actions++
		}
		if speech.Curto {
			if *speech.Seat != o.owner {
				return fmt.Errorf("invalid curto speaker")
			}
			actions++
		}
		if speech.Ultimatum {
			if *speech.Seat != o.owner {
				return fmt.Errorf("invalid ultimatum speaker")
			}
			actions++
		}
		if speech.Decision != "" {
			if *speech.Seat != o.owner {
				return fmt.Errorf("invalid decision speaker")
			}
			actions++
		}
		if actions != 1 {
			return fmt.Errorf("invalid context speech action")
		}
	}
	o.handIndex, o.hasContext = *ctx.HandIndex, true
	o.speeches = ctx.Speeches
	copy(o.priorTotals[:], ctx.PriorTotals)
	return nil
}

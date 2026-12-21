package bridge

import (
	"fmt"
	"strings"

	"cardmaster-local/server/plugin"
)

// ParseCall reads a wire call code: "X", "XX" or a bid such as "1C", "4H",
// "3NT" (level 1..7 then C/D/H/S/NT). Pass is not a bid code on the wire (it
// travels as {"pass":true}), so "P" is rejected here.
func ParseCall(code string) (Call, error) {
	switch code {
	case "X":
		return DoubleCall, nil
	case "XX":
		return RedoubleCall, nil
	}
	if len(code) < 2 || code[0] < '1' || code[0] > '7' {
		return Call{}, fmt.Errorf("bridge: bad call %q", code)
	}
	level := int(code[0] - '0')
	for s := Clubs; s <= NoTrump; s++ {
		if code[1:] == s.String() {
			return BidCall(level, s), nil
		}
	}
	return Call{}, fmt.Errorf("bridge: bad call %q", code)
}

// ParseCard reads a wire card code, rank then suit: "AS", "TD", "2C".
func ParseCard(code string) (Card, error) {
	if len(code) != 2 {
		return 0, fmt.Errorf("bridge: bad card %q", code)
	}
	r := strings.IndexByte("23456789TJQKA", code[0])
	s := strings.IndexByte("CDHS", code[1])
	if r < 0 || s < 0 {
		return 0, fmt.Errorf("bridge: bad card %q", code)
	}
	return NewCard(Suit(s), Rank(r+2)), nil
}

// BotTier is MarvinTheBot, the entry-level Bridge-specific tier.
const BotTier = "h0"

// All Bridge tiers, including stored h0, use the same partnership system.
const bridgeConventionProfile = "bbo-2over1-sayc"

type botProvider struct{}

// NewBotProvider returns the Bridge bot factory.
func NewBotProvider() plugin.BotProvider { return botProvider{} }

// NewBot returns a Bridge-specific tier. Public view seeds make play reproducible;
// auction conventions do not depend on tier or seed.
func (botProvider) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	switch tier {
	case "bot_astrb":
		return &astrbBot{}, nil
	case "bot_almirante":
		return &botAlmirante{}, nil
	case "bot_timoneiro":
		return &botTimoneiro{}, nil
	case "h0", "h1":
		return &bridgeBasicBot{standard: tier == "h1"}, nil
	default:
		return nil, plugin.ErrUnknownTier
	}
}

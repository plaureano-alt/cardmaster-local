
package live

import (
	"encoding/json"
	"fmt"
	"testing"

	"cardmaster-local/server/plugin"
)

type menuBot struct{}

func (menuBot) NewBot(string, int64) (plugin.BotPlayer, error) { return menuBot{}, nil }
func (menuBot) Decide(_ any, legal any) (map[string]any, error) {
	raw, _ := json.Marshal(legal)
	var menu map[string]json.RawMessage
	_ = json.Unmarshal(raw, &menu)
	for _, key := range []string{"bid", "pass", "play", "auction_decision", "set_trump", "declare", "trump_choice"} {
		if key == "pass" {
			if string(menu[key]) == "true" {
				return map[string]any{"pass": true}, nil
			}
			continue
		}
		var values []any
		_ = json.Unmarshal(menu[key], &values)
		if len(values) > 0 {
			return map[string]any{key: values[0]}, nil
		}
	}
	return nil, fmt.Errorf("empty menu")
}

func silentPrice(t *testing.T, code string) *Session {
	t.Helper()
	s := beginAtAuctionHand(t)
	if err := s.applyBidLocked(s.table.Auction.Current(), code); err != nil {
		t.Fatal(err)
	}
	for !s.table.Auction.Closed() {
		if err := s.applyPassLocked(s.table.Auction.Current()); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func exhaustLiveOffers(t *testing.T, s *Session) {
	t.Helper()
	for len(s.table.Auction.Active()) > 0 {
		if s.table.Auction.Best == nil {
			return
		}
		if err := s.applyAuctionDecisionLocked(s.beneficiado, "curto"); err != nil {
			t.Fatal(err)
		}
		if err := s.applyPassLocked(s.table.Auction.Current()); err != nil {
			t.Fatal(err)
		}
	}
}

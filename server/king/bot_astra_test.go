package king_test

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/live"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
)

type object = map[string]any
type observe func(plugin.BotPlayer, object, object) (object, error)
type observingBot func(any, any) (object, error)

func (f observingBot) Decide(v, l any) (object, error) { return f(v, l) }

func (f observe) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	b, err := king.NewBotProvider().NewBot(tier, seed)
	if err != nil {
		return nil, err
	}
	return observingBot(func(v, l any) (object, error) { return f(b, v.(object), l.(object)) }), nil
}

// Exercise the very same session/view builder as cmd/lab. In particular no
// test reconstruction decides who opened a sold hand or fills in its history.
func astraGame(t *testing.T, seed int64, tier string, f observe) {
	t.Helper()
	room, err := hub.NewHub().Create("king")
	if err != nil {
		t.Fatal(err)
	}
	s := live.NewWithSource(room, rand.NewSource(seed))
	s.UseBotProvider(f)
	s.UseBotTiers([]string{tier, tier, tier, tier})
	if err := s.BeginAt(int(seed % 4)); err != nil {
		t.Fatal(err)
	}
	for h := 0; h < protocol.HandsPerGame; h++ {
		if h != 0 {
			if err := s.PlayNextHand(); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.Drive(); err != nil {
			t.Fatal(err)
		}
	}
	if !s.GameEnded() {
		t.Fatal("game did not finish")
	}
}

func astraBot(t *testing.T) plugin.BotPlayer {
	t.Helper()
	b, err := king.NewBotProvider().NewBot("bot_astra", 374)
	if err != nil {
		t.Fatalf("seat bot_astra: %v", err)
	}
	return b
}

func assertAstraLegal(t *testing.T, m, l object) {
	t.Helper()
	if len(m) == 1 {
		if declaration, ok := m["declare"]; ok {
			// Owner declaration after a refusal (#86 G2): a member of the menu.
			menu, _ := l["declare"].([]any)
			raw, _ := json.Marshal(declaration)
			for _, candidate := range menu {
				allowed, _ := json.Marshal(candidate)
				if string(raw) == string(allowed) {
					return
				}
			}
		}
		if declaration, ok := m["set_trump"]; ok {
			for _, candidate := range l["set_trump"].([]any) {
				if reflect.DeepEqual(declaration, candidate) {
					return
				}
			}
		}
		for _, k := range []string{"play", "bid", "auction_decision"} {
			if token, ok := m[k].(string); ok && slices.Contains(l[k].([]any), any(token)) {
				return
			}
		}
		if m["pass"] == true && l["pass"] == true {
			return
		}
	}
	t.Fatalf("reply %v outside host legal %v", m, l)
}

func astraSoldPosition(t *testing.T) (view, legal object) {
	t.Helper()
	astraGame(t, 242, "h0", func(b plugin.BotPlayer, v, l object) (object, error) {
		a := v["auction"].(object)
		if v["phase"] == "auction" {
			if v["declarer"] == v["you"] {
				return object{"auction_decision": "accept"}, nil
			}
			// Second speaker buys. Neither possible 8+ opening is beneficiado+1.
			if v["you"] == (a["dono"].(int)+2)%4 && a["current_bid"] == nil {
				return object{"bid": "8+"}, nil
			}
			return object{"pass": true}, nil
		}
		trick, _ := v["trick"].(object)
		if _, sold := v["contract"].(object); sold && view == nil && len(v["history"].([]any)) == 3 &&
			trick != nil && len(trick["plays"].([]any)) == 2 && len(l["play"].([]any)) >= 2 {
			view, legal = v, l
		}
		return b.Decide(v, l)
	})
	if view == nil {
		t.Fatal("fixture did not capture a sold mid-hand position")
	}
	return view, legal
}

func clonePublic(x any) any {
	switch v := x.(type) {
	case object:
		m := make(object, len(v))
		for k, e := range v {
			m[k] = clonePublic(e)
		}
		return m
	case []any:
		s := make([]any, len(v))
		for i, e := range v {
			s[i] = clonePublic(e)
		}
		return s
	default:
		return v
	}
}

func TestAstraRequiresConsistentEvidence(t *testing.T) {
	b := astraBot(t)
	base, menu := astraSoldPosition(t)
	if m, err := b.Decide(base, menu); err != nil {
		t.Fatal(err)
	} else {
		assertAstraLegal(t, m, menu)
	}
	hist := func(v object) object { return v["history"].([]any)[0].(object) }
	cases := map[string]func(v, l object){
		"missing history":   func(v, l object) { delete(v, "history") },
		"erased history":    func(v, l object) { v["history"] = v["history"].([]any)[:0] },
		"malformed history": func(v, l object) { v["history"] = "" },
		"short trick":       func(v, l object) { h := hist(v); h["plays"] = h["plays"].([]any)[:3] },
		"beneficiado plus one instead of opening leader": func(v, l object) {
			h := hist(v)
			lead := (v["auction"].(object)["dono"].(int) + 1) % 4
			h["lead"] = lead
			for i, p := range h["plays"].([]any) {
				p.(object)["seat"] = (lead + i) % 4
			}
		},
		"wrong next leader":  func(v, l object) { h := v["history"].([]any)[1].(object); h["lead"] = (h["lead"].(int) + 1) % 4 },
		"missing play seat":  func(v, l object) { delete(hist(v)["plays"].([]any)[0].(object), "seat") },
		"wrong current seat": func(v, l object) { v["trick"].(object)["plays"].([]any)[1].(object)["seat"] = v["you"] },
		"noninteger seat":    func(v, l object) { v["you"] = 0.5 },
		"bad owner":          func(v, l object) { v["contract"].(object)["owner"] = 4 },
		"C ten":              func(v, l object) { hist(v)["plays"].([]any)[0].(object)["card"] = "TC" },
		"noncanonical token": func(v, l object) { h := v["hand"].([]any); h[0] = " " + h[0].(string) },
		"duplicate in hand":  func(v, l object) { h := v["hand"].([]any); h[0] = h[1] },
		"duplicate across tricks": func(v, l object) {
			v["trick"].(object)["plays"].([]any)[0].(object)["card"] = hist(v)["plays"].([]any)[0].(object)["card"]
		},
		"wrong hand size":                func(v, l object) { v["hand"] = v["hand"].([]any)[1:] },
		"wrong trick totals":             func(v, l object) { v["tricks_won"] = object{} },
		"missing trump":                  func(v, l object) { delete(v, "trump") },
		"unknown phase":                  func(v, l object) { v["phase"] = "play" },
		"illegal token among candidates": func(v, l object) { l["play"].([]any)[0] = "TC" },
		"false singleton menu":           func(v, l object) { l["play"] = l["play"].([]any)[:1] },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			v, l := clonePublic(base).(object), clonePublic(menu).(object)
			mutate(v, l)
			if m, err := b.Decide(v, l); err == nil || !strings.HasPrefix(err.Error(), "bot_astra:") || m != nil {
				t.Fatalf("unjustified move: %v, err=%v", m, err)
			}
		})
	}
}

func TestKingFollowHeartsBotChoices(t *testing.T) {
	for _, tc := range []struct{ lead, want string }{{"3H", "2H"}, {"AH", "KH"}} {
		for _, tier := range []string{"bot_astra", "bot_orla", "bot_gptk", "h1"} {
			t.Run(tier+"/"+tc.lead, func(t *testing.T) {
				v := object{"phase": "playing", "you": 0, "declarer": -1, "auction": object{"dono": 2},
					"contract": "no_king_of_hearts", "trump": nil, "first_leader": 3,
					"tricks_won": object{"3": 2}, "hand": []any{"6C", "7C", "8C", "2D", "3D", "4D", "5D", "6D", "2S", "KH", "2H"},
					"history": []any{
						object{"lead": 3, "plays": []any{object{"seat": 3, "card": "AC"}, object{"seat": 0, "card": "4C"}, object{"seat": 1, "card": "9C"}, object{"seat": 2, "card": "2C"}}},
						object{"lead": 3, "plays": []any{object{"seat": 3, "card": "KC"}, object{"seat": 0, "card": "5C"}, object{"seat": 1, "card": "10C"}, object{"seat": 2, "card": "3C"}}},
					}, "trick": object{"lead": 3, "plays": []any{object{"seat": 3, "card": tc.lead}}}}
				l := object{"pass": false, "bid": []any{}, "play": []any{"KH", "2H"}}
				bot, err := king.NewBotProvider().NewBot(tier, 523)
				if err != nil {
					t.Fatal(err)
				}
				got, err := bot.Decide(v, l)
				if err != nil || got["play"] != tc.want {
					t.Fatalf("got %v, %v; want %s", got, err, tc.want)
				}
			})
		}
	}
}

func TestAstraDeterministic(t *testing.T) {
	v, l := astraSoldPosition(t)
	b := astraBot(t)
	m, err := b.Decide(v, l)
	if err != nil {
		t.Fatal(err)
	}
	for _, player := range []plugin.BotPlayer{b, astraBot(t)} {
		n, err := player.Decide(v, l)
		if err != nil || !reflect.DeepEqual(m, n) {
			t.Fatalf("replay: %v/%v, %v", m, n, err)
		}
	}
}

func TestAstraLeavesTheKingWithAnotherSeat(t *testing.T) {
	// Trick one, last to act. AC wins the only penalty; 2C is guaranteed
	// to leave it with seat 1. Put the losing decision FIRST in the host list.
	v := object{"phase": "playing", "you": 2, "declarer": -1, "trump": nil, "contract": "no_king_of_hearts",
		"auction": object{"dono": 2, "current_bid": nil, "active_bidders": []any{}}, "history": []any{}, "tricks_won": object{},
		"hand":  []any{"AC", "2C", "2D", "3D", "4D", "5D", "6D", "7D", "8D", "2H", "3H", "4S", "10S"},
		"trick": object{"lead": 3, "plays": []any{object{"seat": 3, "card": "7C"}, object{"seat": 0, "card": "KH"}, object{"seat": 1, "card": "QC"}}}}
	l := object{"pass": false, "bid": []any{}, "play": []any{"AC", "2C"}}
	if m, err := astraBot(t).Decide(v, l); err != nil || m["play"] != "2C" {
		t.Fatalf("got %v, %v; want 2C", m, err)
	}
}

func TestAstraRejectsImpossibleHiddenHands(t *testing.T) {
	// A heart opening in NoHearts requires an all-heart hand. On the
	// first trick the leader would need 13 hearts, but we hold two of them.
	v := object{"phase": "playing", "you": 2, "declarer": -1, "trump": nil, "contract": "no_hearts",
		"auction": object{"dono": 2, "current_bid": nil, "active_bidders": []any{}}, "history": []any{}, "tricks_won": object{},
		"hand":  []any{"AC", "2C", "2D", "3D", "4D", "5D", "6D", "7D", "8D", "2H", "3H", "4S", "10S"},
		"trick": object{"lead": 3, "plays": []any{object{"seat": 3, "card": "7H"}, object{"seat": 0, "card": "KH"}, object{"seat": 1, "card": "QH"}}}}
	l := object{"pass": false, "bid": []any{}, "play": []any{"2H", "3H"}}
	if m, err := astraBot(t).Decide(v, l); m != nil || err == nil || !strings.HasPrefix(err.Error(), "bot_astra: deal:") {
		t.Fatalf("impossible deal: %v, %v", m, err)
	}
}

func TestAstraRejectsAReappearingSuit(t *testing.T) {
	// Seat 0 discarded on clubs in trick 1 but produces 4C in trick 2.
	v := object{"phase": "playing", "you": 3, "declarer": -1, "trump": nil, "contract": "no_tricks", "trick": nil,
		"auction": object{"dono": 2, "current_bid": nil, "active_bidders": []any{}}, "tricks_won": object{"1": 1, "3": 1},
		"hand": []any{"8C", "9C", "10C", "5D", "6D", "7D", "8D", "9D", "2H", "3H", "4S"},
		"history": []any{
			object{"lead": 3, "plays": []any{object{"seat": 3, "card": "7C"}, object{"seat": 0, "card": "2S"}, object{"seat": 1, "card": "QC"}, object{"seat": 2, "card": "3C"}}},
			object{"lead": 1, "plays": []any{object{"seat": 1, "card": "2D"}, object{"seat": 2, "card": "3D"}, object{"seat": 3, "card": "4D"}, object{"seat": 0, "card": "4C"}}},
		}}
	l := object{"pass": false, "bid": []any{}, "play": v["hand"]}
	if m, err := astraBot(t).Decide(v, l); m != nil || err == nil || !strings.HasPrefix(err.Error(), "bot_astra:") {
		t.Fatalf("reappearing suit: %v, %v", m, err)
	}
}

func TestAstraReasonsFromLiveGames(t *testing.T) {
	_ = astraBot(t) // The live host otherwise makes the entire game fall back on a missing tier.
	var plays, auctions, games int
	var elapsed time.Duration
	failures := map[string]int{"view": 0, "deal": 0, "rollout": 0, "no candidate": 0}
	for games < 9 && plays < 2400 {
		astraGame(t, int64(1701+games), "bot_astra", func(b plugin.BotPlayer, v, l object) (object, error) {
			start := time.Now()
			m, err := b.Decide(v, l)
			if v["phase"] == "playing" {
				elapsed += time.Since(start)
				plays++
			} else {
				auctions++
			}
			if err != nil {
				stage, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), "bot_astra: "), ":")
				failures[stage]++
				t.Fatalf("decision %d: %v; failures=%v; view=%v", plays, err, failures, v)
			}
			assertAstraLegal(t, m, l)
			return m, nil
		})
		games++
	}
	if plays < 2400 || auctions == 0 {
		t.Fatalf("insufficient live coverage: plays=%d auctions=%d", plays, auctions)
	}
	t.Logf("live games=%d play_decisions=%d auction_decisions=%d view_failures=%d deal_rejections=%d rollout_failures=%d no_candidate=%d mean_play_ms=%.3f", games, plays, auctions, failures["view"], failures["deal"], failures["rollout"], failures["no candidate"], float64(elapsed)/float64(time.Millisecond)/float64(plays))
}

func TestAstraAuction(t *testing.T) {
	b := astraBot(t)
	low := "2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S"
	// Winners in EVERY suit: in nulos this hand must take the opening
	// trick, whereas in a sold sem trunfo it can run all thirteen.
	solid := "AC KC QC AD KD QD AH KH QH AS KS QS JS"
	for _, tc := range []struct {
		name, hand string
		calls      []string
		seat       int
		answer     bool
		want       string
	}{
		{"strong hand buys the cheapest positive mão de leilão", solid, nil, 1, false, "1+"},
		{"strong hand raises below 8+", "AS KS QS JS 10S 9S 8S 7S 6S 2C 3C 2D 3D", []string{"3+"}, 2, false, "4+"},
		{"strong hand overcalls 8+", "AS KS QS JS 10S 9S 8S 7S 6S 5S 4S 3S 2S", []string{"8+"}, 2, false, "9+"},
		// #430: correctly modeled standing Up bids make buying nulos valuable,
		// even after paying the full 75/150 tribute introduced by #115.
		{"earlier speaker buys paid preference", low, []string{"1+", "3+", "pass"}, 1, false, "1-"},
		{"later speaker buys paid raise", low, []string{"3+"}, 2, false, "2-"},
		{"8+ closes the nulos rung", low, []string{"8+"}, 2, false, "pass"},
		{"a passed speaker cannot bid or pass again", solid, []string{"pass", "2+"}, 1, false, "error"},
		{"beneficiado can only reply to the surviving offer", low, []string{"2+", "pass", "pass"}, 0, true, "legal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := king.NewAuction(0)
			for _, call := range tc.calls {
				seat := a.Current()
				var err error
				if call == "pass" {
					err = a.PassBid(seat)
				} else {
					var bid king.Bid
					bid, err = king.ParseBid(call)
					if err == nil {
						err = a.Place(seat, bid)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			hand, cards := []any{}, []king.Card{}
			for _, s := range strings.Fields(tc.hand) {
				c, err := king.ParseCard(s)
				if err != nil {
					t.Fatal(err)
				}
				cards = append(cards, c)
				hand = append(hand, s)
			}
			active := []any{}
			for _, s := range a.Active() {
				active = append(active, s)
			}
			var best any
			if a.Best != nil {
				best = a.Best.String()
			}
			v := object{"phase": "auction", "you": tc.seat, "declarer": -1, "hand": hand, "trump": nil, "history": []any{}, "trick": nil, "tricks_won": object{}, "contract": nil,
				"auction":        object{"dono": 0, "current_bid": best, "active_bidders": active, "eight_plus_offered": a.EightPlusOffered},
				"bid_evaluation": king.EvaluateBids(cards, king.DefaultBidPolicyWeights())}
			l := object{"pass": false, "bid": []any{}, "play": []any{}}
			if tc.answer {
				v["declarer"] = 0
				l["bid"] = []any{best}
				l["pass"] = true
			} else if a.Current() == tc.seat {
				l["pass"] = true
				for _, rung := range king.Ladder {
					if a.BidAccepted(tc.seat, rung) {
						l["bid"] = append(l["bid"].([]any), rung.String())
					}
				}
			}
			m, err := b.Decide(v, l)
			if tc.want == "error" {
				if err == nil || !strings.HasPrefix(err.Error(), "bot_astra:") || m != nil {
					t.Fatalf("locked seat: %v, %v", m, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertAstraLegal(t, m, l)
			repeat, err := b.Decide(v, l)
			if err != nil || !reflect.DeepEqual(m, repeat) {
				t.Fatalf("auction replay: %v/%v, %v", m, repeat, err)
			}
			got := fmt.Sprint(m["bid"])
			if m["pass"] == true {
				got = "pass"
			}
			if tc.want != "legal" && got != tc.want {
				t.Fatalf("got %s; want %s; legal=%v", got, tc.want, l)
			}
		})
	}
}

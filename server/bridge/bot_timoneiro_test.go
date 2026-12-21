package bridge

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func timoneiroAuctionFixture(t *testing.T, hand string, calls []string, vul Vul) (map[string]any, map[string]any) {
	t.Helper()
	a := NewAuction(North)
	tokens := make([]any, 0, len(calls))
	for _, token := range calls {
		call := PassCall
		if token != "P" {
			var err error
			call, err = ParseCall(token)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := a.Make(call); err != nil {
			t.Fatalf("auction %v: %v", calls, err)
		}
		tokens = append(tokens, token)
	}
	if a.Closed() {
		t.Fatalf("fixture auction already closed: %v", calls)
	}
	handTokens := make([]any, 0, 13)
	seen := make(map[Card]bool)
	for _, token := range strings.Fields(hand) {
		card, err := ParseCard(token)
		if err != nil || seen[card] {
			t.Fatalf("invalid fixture hand %q: %q, %v", hand, token, err)
		}
		seen[card] = true
		handTokens = append(handTokens, token)
	}
	if len(handTokens) != 13 {
		t.Fatalf("fixture has %d cards, want 13: %s", len(handTokens), hand)
	}
	bids := []any{}
	pass := false
	for _, call := range a.LegalCalls() {
		if call.Kind == CallPass {
			pass = true
		} else {
			bids = append(bids, call.String())
		}
	}
	legal := map[string]any{"pass": pass, "bid": bids, "play": []any{}}
	view := map[string]any{
		"you": int(a.Turn()), "phase": "auction", "hand": handTokens,
		"dealer": int(North), "calls": tokens, "seed": int64(71),
		"vul": map[string]any{"code": vul.String(), "ns": vul.Vulnerable(North), "ew": vul.Vulnerable(East)},
	}
	return view, legal
}

func TestBotTimoneiroBidsTheBBOProfile(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 123)
	if err != nil {
		t.Fatalf("provider must seat bot_timoneiro: %v", err)
	}
	profile, ok := bot.(interface{ convProfile() string })
	if !ok || profile.convProfile() != "bbo-2over1-sayc" {
		t.Fatalf("profile = %v, want bbo-2over1-sayc", profile)
	}
	cases := []struct {
		name, hand string
		calls      []string
		vul        Vul
		want       string
	}{
		// #100 replaces the old natural-v1 shortcuts with BBO partnership calls.
		{"balanced five-card major opens NT", "AS KS QS JS 5S AH 7H 6H KD 4D 3D 8C 2C", nil, VulNone, "1NT"},
		{"twelve points open one major", "AS KS QS 8S 2S QH 7H 5H JD 8D 4D 9C 2C", nil, VulNone, "1S"},
		{"balanced fifteen with five-card minor", "AC KC 9C 8C 3C AD 7D 4D KH 8H 2H JS 4S", nil, VulNone, "1NT"},
		{"balanced fourteen is not one notrump", "AC KC 9C 8C 3C AD 7D 4D QH 8H 2H JS 4S", nil, VulNone, "1C"},
		{"balanced seventeen opens notrump", "AS QS 4S AH 8H 6H KD JD 8D KC 7C 3C 2C", nil, VulNone, "1NT"},
		{"balanced eighteen is not one notrump", "AS QS JS AH 8H 6H KD JD 8D KC 7C 3C 2C", nil, VulNone, "1C"},
		{"five-five higher major", "AS KS JS 5S 2S AH QH TH 7H 4H 5D 4D 3C", nil, VulNone, "1S"},
		{"five-five higher minor", "AC KC QC JC 3C AD KD 9D 8D 2D 7H 5S 4S", nil, VulNone, "1D"},
		{"4441 four-four minors", "AC KC 8C 3C AD QD 9D 4D KH JH 7H 2H 2S", nil, VulNone, "1D"},
		{"4432 three-card diamond exception", "AC 4C KD JD 8D AH JH 9H 4H KS QS 8S 2S", nil, VulNone, "1D"},
		{"weak two hearts upper boundary", "AH KH QH JH TH 2H 8S 4S 3S 6D 2D 5C 3C", nil, VulNone, "2H"},
		{"weak two hearts lower boundary", "AH JH 9H 8H 7H 2H 8S 4S 3S 6D 2D 5C 3C", nil, VulNone, "2H"},
		{"eleven points are not a weak two", "AH KH QH JH TH 2H JS 4S 3S 6D 2D 5C 3C", nil, VulNone, "P"},
		{"weak two diamonds", "AD KD QD 9D 8D 2D 8S 4S 3S 6H 2H 5C 3C", nil, VulNone, "2D"},
		{"strong artificial two clubs", "AS KS QS 5S AH KH QH 3H AD KD 4D KC 2C", nil, VulNone, "2C"},
		{"nine playing tricks open two clubs", "AS KS QS JS TS 9S 8S 7S AH AD 2D 2C 3C", nil, VulNone, "2C"},
		{"weak two needs five points", "QH JH 9H 8H 7H 2H 8S 4S 3S 6D 2D 5C 3C", nil, VulNone, "P"},
		{"single major raise", "AH 7H 6H 3H KS 8S 5S 4S QD 6D 4D 8C 2C", []string{"1H", "P"}, VulNone, "2H"},
		{"single major raise at six", "AH 7H 6H 3H QS 8S 5S 4S 7D 6D 4D 8C 2C", []string{"1H", "P"}, VulNone, "2H"},
		{"limit major raise", "KH QH 6H 3H AS JS 7S 4S QD 6D 4D 8C 2C", []string{"1H", "P"}, VulNone, "3H"},
		{"limit major raise at ten", "KH QH 6H 3H AS JS 7S 4S 9D 6D 4D 8C 2C", []string{"1H", "P"}, VulNone, "3H"},
		{"major game force uses Jacoby", "AH KH 7H 3H AS 8S 5S 4S QD 6D 4D 8C 2C", []string{"1H", "P"}, VulNone, "2NT"},
		{"show major before minor support", "KD 7D 3D AS JS 7S 4S QH 6H 4H 8C 5C 2C", []string{"1D", "P"}, VulNone, "1S"},
		{"four hearts cannot respond two hearts", "AH KH 9H 3H QS 7S 4S AD JD 4D KC 8C 2C", []string{"1S", "P"}, VulNone, "2C"},
		{"limited hand uses forcing notrump", "AH KH 9H 3H QS 7S 4S KD 7D 4D 8C 5C 2C", []string{"1S", "P"}, VulNone, "1NT"},
		{"one-level suit is not a jump shift", "AS KS 9S 3S QH 6H 2H AD 8D 5D QC 7C 2C", []string{"1H", "P"}, VulNone, "1S"},
		{"opener rebid is not a two over one", "AS 9S 8S 2S QH 7H 3H KD 6D 4D 8C 5C 3C", []string{"1H", "P", "1S", "P", "2H", "P"}, VulNone, "P"},
		{"three-card support constructive raise", "AS 7S 4S QH 6H 3H KD 5D 2D 8C 6C 4C 2C", []string{"1H", "P"}, VulNone, "2H"},
		{"nine-point NT invitation starts Stayman", "AS 7S 4S QH 6H 3H KD 5D 2D 8C 6C 4C 2C", []string{"1NT", "P"}, VulNone, "2C"},
		{"ten points reaches notrump game", "AS 7S 4S QH 6H 3H KD 5D 2D JC 8C 6C 2C", []string{"1NT", "P"}, VulNone, "3NT"},
		{"seventeen opposite NT asks aces", "AS QS 4S AH 8H 6H KD JD 8D KC 7C 3C 2C", []string{"1NT", "P"}, VulNone, "4C"},
		{"openers balanced nineteen raises notrump to game", "AC QC 8C 3C AD JD 8D KH QH 7H KS 9S 2S", []string{"1C", "P", "1NT", "P"}, VulNone, "3NT"},
		{"takeout double", "AH KH 7H 3H AD QD 8D 4D KC QC 5C 2C 6S", []string{"1S"}, VulNone, "X"},
		{"takeout double at twelve", "AH 7H 3H 2H AD JD 8D 4D KC 5C 3C 2C 6S", []string{"1S"}, VulNone, "X"},
		{"one-level major overcall", "AH KH JH 9H 4H 8S 6S 3S 7D 4D 2D 5C 3C", []string{"1D"}, VulNone, "1H"},
		{"minor overcall needs eight HCP", "AD KD TD 9D 4D 8S 6S 3S 7H 4H 2H 5C 3C", []string{"1C"}, VulNone, "P"},
		{"do not invent a call", "2S 3S 4S 2H 3H 4H 2D 3D 4D 2C 3C 4C 5C", []string{"7NT"}, VulNone, "P"},
		{"do not call a seven-level takeout", "AH KH 7H 3H AD QD 8D 4D KC QC 5C 2C 6S", []string{"7S"}, VulNone, "P"},
		{"competitive nine-card fit nonvulnerable", "AH 7H 6H 3H KS 8S 5S 4S QD 6D 4D 8C 2C", []string{"1H", "2S"}, VulNone, "3H"},
		{"competitive nine-card fit vulnerable", "AH 7H 6H 3H KS 8S 5S 4S QD 6D 4D 8C 2C", []string{"1H", "2S"}, VulNS, "P"},
		{"EW competitive fit nonvulnerable", "AH 7H 6H 3H KS 8S 5S 4S QD 6D 4D 8C 2C", []string{"1C", "1H", "2S"}, VulNS, "3H"},
		{"EW competitive fit vulnerable", "AH 7H 6H 3H KS 8S 5S 4S QD 6D 4D 8C 2C", []string{"1C", "1H", "2S"}, VulEW, "P"},
		{"slam investigation uses Gerber", "AS KS 5S AH QH 3H KD JD 8D QC 7C 3C 2C", []string{"1NT", "P"}, VulNone, "4C"},
		{"thirty-three combined investigates aces", "AS KS 5S AH QH 3H KD 7D 8D QC 7C 3C 2C", []string{"1NT", "P"}, VulNone, "4C"},
		{"major slam starts Jacoby GF", "AH KH QH 3H AS KS 4S AD JD 4D 8C 5C 2C", []string{"1H", "P"}, VulNone, "2NT"},
		{"aces alone do not promise twelve tricks", "AS 8S 3S AH 7H 2H AD 8D 5D AC 7C 4C 2C", []string{"1NT", "P"}, VulNone, "3NT"},
		{"major slam with aces starts Jacoby GF", "AH 7H 6H 3H AS 8S 5S AD 6D 4D AC 8C 2C", []string{"1H", "P"}, VulNone, "2NT"},
		{"strong majors investigate aces first", "AS KS QS JS AH KH QH 3H AD QD 4D 2C 3C", []string{"1NT", "P"}, VulNone, "4C"},
		{"partner overcall support", "AH KH QH 3H AS KS 4S AD JD 4D 8C 5C 2C", []string{"1C", "1H", "P"}, VulNone, "2H"},
		{"lead-directing notrump double", "AS KS QS JS 4S 7H 5H 2H 8D 4D 2D 6C 3C", []string{"3NT"}, VulNone, "X"},
		{"two clubs forces waiting response", "2S 3S 4S 5S 2H 3H 4H 2D 3D 4D 2C 3C 4C", []string{"2C", "P"}, VulNone, "2D"},
		{"two clubs waiting response without a four-card suit", "2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S", []string{"2C", "P"}, VulNone, "2D"},
		{"two over one patient opener rebid", "AS KS 9S 8S 3S AH QH 7H 4H KD 7D 3C 2C", []string{"1S", "P", "2H", "P"}, VulNone, "2S"},
		{"two over one remains forcing after interference", "AS KS 9S 8S 3S AH QH 7H 4H KD 7D 3C 2C", []string{"1S", "P", "2H", "2S"}, VulNone, "3S"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view, legal := timoneiroAuctionFixture(t, tc.hand, tc.calls, tc.vul)
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			got := "P"
			if bid, ok := move["bid"].(string); ok {
				got = bid
			} else if move["pass"] != true {
				t.Fatalf("not a bid or pass: %v", move)
			}
			if got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func timoneiroPlayFixture(hand, dummy string, you, declarer int, trump string) (map[string]any, map[string]any) {
	toAny := func(text string) []any {
		out := []any{}
		for _, token := range strings.Fields(text) {
			out = append(out, token)
		}
		return out
	}
	cards := toAny(hand)
	view := map[string]any{
		"you": you, "turn": you, "dealer": 0, "phase": "play", "hand": cards,
		"declarer": declarer, "dummy": (declarer + 2) % 4, "dummy_hand": toAny(dummy),
		"trump": trump, "table": []any{}, "calls": []any{}, "seed": int64(71),
		"current": map[string]any{"leader": you, "cards": []any{}},
	}
	return view, map[string]any{"pass": false, "bid": []any{}, "play": cards}
}

func timoneiroTrick(leader int, cards ...string) map[string]any {
	plays := make([]any, 0, len(cards))
	for i, card := range cards {
		plays = append(plays, map[string]any{"seat": (leader + i) % 4, "card": card})
	}
	return map[string]any{"leader": leader, "cards": plays}
}

func TestBotTimoneiroUsesAuctionAndTrickHistory(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 123)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name          string
		view          map[string]any
		legal         map[string]any
		with, without string
	}{}
	{
		view, legal := timoneiroPlayFixture("KS AD", "", 0, 0, "NT")
		view["table"] = []any{timoneiroTrick(1, "2S", "3S", "AS", "4S")}
		view["calls"] = []any{"1NT", "P", "3NT", "P", "P", "P"}
		cases = append(cases, struct {
			name          string
			view          map[string]any
			legal         map[string]any
			with, without string
		}{"spent ace promotes king", view, legal, "KS", "AD"})
	}
	{
		view, legal := timoneiroPlayFixture("KS QS 9S KH QH 5H", "2H", 0, 1, "NT")
		view["table"] = []any{
			timoneiroTrick(1, "TS", "3S", "4S", "5S"),
			timoneiroTrick(1, "JS", "6S", "7S", "8S"),
		}
		view["calls"] = []any{"P", "1NT", "P", "3NT", "P", "P", "P"}
		cases = append(cases, struct {
			name          string
			view          map[string]any
			legal         map[string]any
			with, without string
		}{"switch away from declarers running suit", view, legal, "KH", "KS"})
	}
	{
		view, legal := timoneiroPlayFixture("AS 9S 8S AD 9D", "KH 3D", 0, 0, "H")
		view["table"] = []any{
			timoneiroTrick(0, "2S", "2D", "3S", "4S"),
			timoneiroTrick(3, "2C", "AC", "3C", "4C"),
		}
		view["calls"] = []any{"1H", "P", "2H", "P", "4H", "P", "P", "P"}
		cases = append(cases, struct {
			name          string
			view          map[string]any
			legal         map[string]any
			with, without string
		}{"opponent void changes declarer line", view, legal, "AD", "AS"})
	}
	{
		view, legal := timoneiroPlayFixture("QH 3H AS 2S", "KH 6H 4S 3S", 0, 0, "S")
		view["calls"] = []any{"P", "1H", "P", "P", "1S", "P", "2S", "P", "P", "P"}
		cases = append(cases, struct {
			name          string
			view          map[string]any
			legal         map[string]any
			with, without string
		}{"auction places ace before dummy finesse", view, legal, "3H", "AS"})
	}
	{
		view, legal := timoneiroPlayFixture("AH 3H", "8H", 0, 0, "NT")
		view["table"] = []any{timoneiroTrick(3, "TH", "2H", "5H", "6H")}
		view["current"] = timoneiroTrick(3, "4H")
		view["contract"] = "3NT"
		view["tricks_left"] = 12
		view["calls"] = []any{"1NT", "P", "3NT", "P", "P", "P"}
		cases = append(cases, struct {
			name          string
			view          map[string]any
			legal         map[string]any
			with, without string
		}{"hold up ace to cut the running suit", view, legal, "3H", "AH"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			move, err := bot.Decide(tc.view, tc.legal)
			if err != nil {
				t.Fatalf("with history: %v", err)
			}
			if got := move["play"]; got != tc.with {
				t.Fatalf("with history got %v, want %s", got, tc.with)
			}
			without := make(map[string]any, len(tc.view))
			for k, v := range tc.view {
				without[k] = v
			}
			without["table"], without["calls"] = []any{}, []any{}
			move, err = bot.Decide(without, tc.legal)
			if err != nil {
				t.Fatalf("without history: %v", err)
			}
			if got := move["play"]; got != tc.without {
				t.Fatalf("without history got %v, want %s", got, tc.without)
			}
		})
	}
}

func TestBotTimoneiroSurvivesARandomPartner(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil {
		t.Fatal(err)
	}
	view, legal := timoneiroAuctionFixture(t, "AS 7S 4S QH 6H 3H KD 5D 2D 8C 6C 4C 2C",
		[]string{"7C", "P"}, VulNone)
	move, err := bot.Decide(view, legal)
	if err != nil || move["pass"] != true {
		t.Fatalf("partner's undescribed 7C: move %v, err %v; want a legal pass", move, err)
	}
	view, legal = timoneiroAuctionFixture(t, "2S 3S 4S 5S 2H 3H 4H 2D 3D 4D 2C 3C 4C",
		[]string{"1H", "2C", "P"}, VulNone)
	move, err = bot.Decide(view, legal)
	if err != nil || move["pass"] != true {
		t.Fatalf("partner's undescribed 2C overcall is not a strong opening: move %v, err %v", move, err)
	}
}

func TestBotTimoneiroReportsMissingDescribedMove(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil {
		t.Fatal(err)
	}
	view, _ := timoneiroAuctionFixture(t, "2S 3S 4S 2H 3H 4H 2D 3D 4D 2C 3C 4C 5C", nil, VulNone)
	move, err := bot.Decide(view, map[string]any{"pass": false, "bid": []any{"7NT"}, "play": []any{}})
	if move != nil || err == nil || !strings.HasPrefix(err.Error(), "bot_timoneiro:") {
		t.Fatalf("undescribed only-legal call: move %v, err %v", move, err)
	}
	view, legal := timoneiroPlayFixture("AS", "", 0, 0, "NT")
	legal["play"] = []any{}
	move, err = bot.Decide(view, legal)
	if move != nil || err == nil || !strings.HasPrefix(err.Error(), "bot_timoneiro:") {
		t.Fatalf("empty play set: move %v, err %v", move, err)
	}
}

func TestBotTimoneiroControlsTheExposedDummy(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil {
		t.Fatal(err)
	}
	view, legal := timoneiroPlayFixture("AS 2S", "KH 4H", 0, 0, "NT")
	view["turn"] = 2
	view["current"] = timoneiroTrick(1, "5H")
	legal["play"] = []any{"KH", "4H"}
	move, err := bot.Decide(view, legal)
	if err != nil || move["play"] != "4H" {
		t.Fatalf("dummy's second-hand play = %v, %v; want 4H", move, err)
	}
}

func TestBotTimoneiroPreservesPartnerWinner(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil {
		t.Fatal(err)
	}
	view, legal := timoneiroPlayFixture("AH 3H", "", 0, 1, "NT")
	view["current"] = timoneiroTrick(2, "TH", "2H")
	move, err := bot.Decide(view, legal)
	if err != nil || move["play"] != "3H" {
		t.Fatalf("partner already winning: %v, %v; want 3H", move, err)
	}
}

func TestBotTimoneiroDoesNotTreatHiddenDummyAsVoid(t *testing.T) {
	bot, err := NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil {
		t.Fatal(err)
	}
	view, legal := timoneiroPlayFixture("KH QH AC TC 8C 3C", "", 0, 1, "S")
	view["dummy_hand"] = nil
	move, err := bot.Decide(view, legal)
	if err != nil || move["play"] != "3C" {
		t.Fatalf("unrevealed dummy: %v, %v; want the fourth-best club", move, err)
	}
	view["dummy_hand"] = []any{"2H"}
	move, err = bot.Decide(view, legal)
	if err != nil || move["play"] != "KH" {
		t.Fatalf("dummy known short in hearts: %v, %v; want the sequence top", move, err)
	}
}

func TestBridgeTiersAreBridgeSpecific(t *testing.T) {
	files, err := parser.ParseDir(token.NewFileSet(), ".", func(info os.FileInfo) bool {
		return !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range files {
		for name, file := range pkg.Files {
			ast.Inspect(file, func(node ast.Node) bool {
				if id, ok := node.(*ast.Ident); ok && id.Name == "random"+"Bot" {
					t.Errorf("%s still shares a random bot", name)
				}
				return true
			})
		}
	}
	for _, tier := range []string{"h0", "h1", "bot_timoneiro", "bot_almirante"} {
		bot, err := NewBotProvider().NewBot(tier, 71)
		if err != nil {
			t.Fatal(err)
		}
		if bot.(interface{ convProfile() string }).convProfile() != bridgeConventionProfile {
			t.Fatal(tier)
		}
		if _, ok := bot.(ExplainedBot); !ok {
			t.Fatalf("%s cannot explain calls", tier)
		}
	}
}

func timoneiroEngineView(board Board, auction *Auction, round *Round) (map[string]any, map[string]any) {
	toAny := func(cards []Card) []any {
		out := make([]any, 0, len(cards))
		for _, card := range cards {
			out = append(out, card.String())
		}
		return out
	}
	calls := make([]any, 0, len(auction.Calls()))
	for _, call := range auction.Calls() {
		calls = append(calls, call.String())
	}
	you := auction.Turn()
	phase := "auction"
	hand := board.Hands[you][:]
	legal := map[string]any{"pass": false, "bid": []any{}, "play": []any{}}
	view := map[string]any{
		"dealer": int(board.Dealer), "board": board.Number, "calls": calls,
		"vul":  map[string]any{"code": board.Vul.String(), "ns": board.Vul.Vulnerable(North), "ew": board.Vul.Vulnerable(East)},
		"seed": int64(71),
	}
	if round == nil {
		bids := []any{}
		for _, call := range auction.LegalCalls() {
			if call.Kind == CallPass {
				legal["pass"] = true
			} else {
				bids = append(bids, call.String())
			}
		}
		legal["bid"] = bids
	} else {
		you = round.Controller()
		phase = "play"
		hand = round.Hand(you)
		contract := round.Contract()
		view["declarer"] = int(contract.Declarer)
		view["dummy"] = int(contract.Dummy)
		view["turn"] = int(round.Turn())
		view["trump"] = contract.Suit.String()
		view["contract"] = BidCall(contract.Level, contract.Suit).String()
		view["dummy_hand"] = nil
		if dummy, ok := round.DummyReveal(); ok {
			view["dummy_hand"] = toAny(dummy.Hand)
		}
		table := []any{}
		for _, trick := range round.CompletedTricks() {
			codes := make([]string, len(trick.Cards))
			for i, card := range trick.Cards {
				codes[i] = card.String()
			}
			table = append(table, timoneiroTrick(int(trick.Leader), codes...))
		}
		cur := round.CurrentTrick()
		codes := make([]string, len(cur.Cards))
		for i, card := range cur.Cards {
			codes[i] = card.String()
		}
		view["table"] = table
		view["current"] = timoneiroTrick(int(cur.Leader), codes...)
		view["tricks_left"] = 13 - len(table)
		legal["play"] = toAny(round.Legal())
	}
	view["you"], view["phase"], view["hand"] = int(you), phase, toAny(hand)
	return view, legal
}

func TestBotTimoneiroNeverPlaysAnIllegalCall(t *testing.T) {
	var bots [4]*botTimoneiro
	for seat := range bots {
		bots[seat] = &botTimoneiro{}
	}
	for seed := int64(1); seed <= 25; seed++ {
		for boardIndex := 0; boardIndex < 4; boardIndex++ {
			finished := false
			for redeal := 0; redeal < 64 && !finished; redeal++ {
				board := Deal(seed*100+int64(redeal), boardIndex)
				auction := NewAuction(board.Dealer)
				for n := 0; !auction.Closed(); n++ {
					if n >= 312 {
						t.Fatalf("seed %d board %d auction did not terminate", seed, boardIndex)
					}
					view, legal := timoneiroEngineView(board, auction, nil)
					move, err := bots[auction.Turn()].Decide(view, legal)
					if err != nil {
						t.Fatalf("seed %d board %d auction: %v", seed, boardIndex, err)
					}
					call := PassCall
					if code, ok := move["bid"].(string); ok {
						call, err = ParseCall(code)
						if err != nil {
							t.Fatal(err)
						}
					} else if move["pass"] != true {
						t.Fatalf("invalid call shape %v", move)
					}
					if err := auction.Make(call); err != nil {
						t.Fatalf("seed %d board %d engine rejected %v: %v", seed, boardIndex, move, err)
					}
				}
				contract, ok := auction.Contract()
				if !ok {
					continue
				}
				round := NewRound(board, contract)
				for n := 0; n < 52; n++ {
					view, legal := timoneiroEngineView(board, auction, round)
					move, err := bots[round.Controller()].Decide(view, legal)
					if err != nil {
						t.Fatalf("seed %d board %d play %d: %v", seed, boardIndex, n, err)
					}
					code, ok := move["play"].(string)
					if !ok {
						t.Fatalf("invalid play shape %v", move)
					}
					card, err := ParseCard(code)
					if err != nil {
						t.Fatal(err)
					}
					if err := round.Play(card); err != nil {
						t.Fatalf("seed %d board %d engine rejected %v: %v", seed, boardIndex, move, err)
					}
				}
				if !round.Finished() || len(round.CompletedTricks()) != 13 {
					t.Fatalf("seed %d board %d did not finish", seed, boardIndex)
				}
				finished = true
			}
			if !finished {
				t.Fatalf("seed %d board %d exhausted redeals", seed, boardIndex)
			}
		}
	}
}

func timoneiroSourceViewKeys(source []byte) (map[string]bool, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "bot_timoneiro.go", source, 0)
	if err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, rhs := range node.Rhs {
				if ident, ok := rhs.(*ast.Ident); ok && ident.Name == "view" {
					err = fmt.Errorf("root view aliases are not auditable")
					return false
				}
			}
		case *ast.ValueSpec:
			for _, value := range node.Values {
				if ident, ok := value.(*ast.Ident); ok && ident.Name == "view" {
					err = fmt.Errorf("root view aliases are not auditable")
					return false
				}
			}
		}
		index, ok := node.(*ast.IndexExpr)
		if !ok {
			return true
		}
		ident, ok := index.X.(*ast.Ident)
		if !ok || ident.Name != "view" {
			return true
		}
		literal, ok := index.Index.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			err = fmt.Errorf("dynamic view key is not auditable")
			return false
		}
		key, unquoteErr := strconv.Unquote(literal.Value)
		if unquoteErr != nil {
			err = unquoteErr
			return false
		}
		keys[key] = true
		return true
	})
	return keys, err
}

func TestBotTimoneiroReadsNoHiddenInformation(t *testing.T) {
	builder, err := parser.ParseFile(token.NewFileSet(), "../live/bridge_live.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	published := map[string]bool{}
	for _, decl := range builder.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "buildBridgeBotView" {
			continue
		}
		for _, stmt := range fn.Body.List {
			ret, ok := stmt.(*ast.ReturnStmt)
			if !ok || len(ret.Results) != 2 {
				continue
			}
			object, ok := ret.Results[0].(*ast.CompositeLit)
			if !ok {
				continue
			}
			if _, ok := object.Type.(*ast.MapType); !ok {
				continue
			}
			for _, element := range object.Elts {
				pair, ok := element.(*ast.KeyValueExpr)
				if !ok {
					t.Fatalf("unrecognised published view element %T", element)
				}
				lit, ok := pair.Key.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("nonliteral published key %T", pair.Key)
				}
				key, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				published[key] = true
			}
		}
	}
	if len(published) < 20 || !published["current"] || !published["table"] || !published["calls"] {
		t.Fatalf("could not extract the public builder's keys: %v", published)
	}
	source, err := os.ReadFile("bot_timoneiro.go")
	if err != nil {
		t.Fatal(err)
	}
	used, err := timoneiroSourceViewKeys(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"hand", "calls", "table", "current", "seed"} {
		if !used[required] {
			t.Errorf("bot does not read required public key %q", required)
		}
	}
	for key := range used {
		if !published[key] {
			t.Errorf("bot reads unpublished view key %q", key)
		}
	}
	hidden, err := timoneiroSourceViewKeys([]byte(`package p; func f(view map[string]any) { _ = view["hidden_hands"] }`))
	if err != nil || !hidden["hidden_hands"] || published["hidden_hands"] {
		t.Fatal("source guard failed its hidden-key mutation check")
	}
	_, err = timoneiroSourceViewKeys([]byte(`package p; func f(view map[string]any, key string) { _ = view[key] }`))
	if err == nil {
		t.Fatal("source guard must reject dynamic view keys")
	}
	_, err = timoneiroSourceViewKeys([]byte(`package p; func f(view map[string]any) { alias := view; _ = alias["hidden_hands"] }`))
	if err == nil {
		t.Fatal("source guard must reject aliases of the root view")
	}
}

func TestBotTimoneiroPackageNamesAndImportsAreIsolated(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "bot_timoneiro.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range file.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil || (path != "fmt" && path != "sort") {
			t.Errorf("unexpected import %q (stdlib-only, offline bot)", imp.Path.Value)
		}
	}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Recv == nil && !strings.Contains(strings.ToLower(decl.Name.Name), "timoneiro") {
				t.Errorf("unprefixed package function %s", decl.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if !strings.Contains(strings.ToLower(spec.Name.Name), "timoneiro") {
						t.Errorf("unprefixed package type %s", spec.Name.Name)
					}
				case *ast.ValueSpec:
					for _, name := range spec.Names {
						if !strings.Contains(strings.ToLower(name.Name), "timoneiro") {
							t.Errorf("unprefixed package value %s", name.Name)
						}
					}
				}
			}
		}
	}
}

func TestBotTimoneiroDeterministicOnPublicState(t *testing.T) {
	view, legal := timoneiroPlayFixture("AS KS QS 4S AH KH 3H 2D", "AD", 0, 0, "NT")
	view["table"] = []any{timoneiroTrick(1, "2C", "3C", "4C", "5C")}
	first, err := NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewBotProvider().NewBot("bot_timoneiro", 999)
	if err != nil {
		t.Fatal(err)
	}
	a, err := first.Decide(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		got, err := second.Decide(view, legal)
		if err != nil || !reflect.DeepEqual(got, a) {
			t.Fatalf("same view gave %v, %v; first %v", got, err, a)
		}
	}
}

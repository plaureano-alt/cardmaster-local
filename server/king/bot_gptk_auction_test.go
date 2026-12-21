package king

import (
	"fmt"
	"strings"
	"testing"
)

// Testes do leilão próprio do BotGPTK (Gitea #132). O oráculo é o C de
// referência, compilado a partir de external_bots/king-botgpt/kingbot.c sem
// lhe tocar: o mesmo menu de vozes vai para o C e para o Go.

// gptkAuctionView constrói a vista pública de um leilão com dono=0. standing
// vazio significa «sem oferta»; declarer>=0 é a vez do dono responder ao fecho.
func gptkAuctionView(you int, hand []Card, standing string, bidder int, declarer int, eightPlus bool) map[string]any {
	active := []any{1, 2, 3}
	if declarer >= 0 {
		active = []any{bidder} // ao fecho só resta o licitante em vigor
	}
	var current any
	auction := map[string]any{
		"dono":               0,
		"active_bidders":     active,
		"eight_plus_offered": eightPlus,
	}
	if standing != "" {
		current = standing
		auction["current_bidder"] = bidder
	}
	auction["current_bid"] = current
	return map[string]any{
		"phase":      "auction",
		"you":        you,
		"declarer":   declarer,
		"auction":    auction,
		"hand":       cardsToAny(hand),
		"history":    []any{},
		"tricks_won": map[string]any{},
		"trick":      nil,
		"trump":      nil,
		"contract":   nil,
	}
}

// gptkBidderMenu devolve o menu legal de um licitante e as vozes do C.
func gptkBidderMenu(a *Auction, seat int) (map[string]any, []string) {
	bids := []any{}
	voices := []string{"voice pass pass -"}
	for _, bid := range Ladder {
		if a.BidAccepted(seat, bid) {
			bids = append(bids, bid.String())
			voices = append(voices, fmt.Sprintf("voice bid_%s bid %s", bid, bid))
		}
	}
	return map[string]any{"pass": true, "bid": bids}, voices
}

func gptkHand(tokens string) []Card {
	var hand []Card
	for _, token := range strings.Fields(tokens) {
		card, err := ParseCard(token)
		if err != nil {
			panic(err)
		}
		hand = append(hand, card)
	}
	return hand
}

func gptkDecide(t *testing.T, seed int64, view, legal map[string]any) (map[string]any, error) {
	t.Helper()
	bot, err := NewBotProvider().NewBot("bot_gptk", seed)
	if err != nil {
		t.Fatal(err)
	}
	return bot.Decide(view, legal)
}

// Mão fortíssima em paus: abre positivo. O C valoriza o lance pelo preço cheio
// (25 x N, sem teto), logo o degrau mais barato que garante a compra, 1+, é o
// que ele escolhe; nunca passa nem vai a nulos.
func TestGPTKAuctionOpensPositiveWithALongSuit(t *testing.T) {
	hand := gptkHand("AC KC QC JC 10C 9C 8C AD KD 2H 3H 2S 3S")
	menu, _ := gptkBidderMenu(NewAuction(0), 1)
	move, err := gptkDecide(t, 7, gptkAuctionView(1, hand, "", -1, -1, false), menu)
	if err != nil {
		t.Fatal(err)
	}
	bid, _ := move["bid"].(string)
	parsed, perr := ParseBid(bid)
	if perr != nil || parsed.Direction != Up {
		t.Fatalf("mão de paus longa: esperava um lance positivo (N+), obtive %v", move)
	}
}

// Mão sem nada que valha vazas, mas com baixas por todo o lado: abre nulos.
func TestGPTKAuctionOpensNulosWithALowHand(t *testing.T) {
	hand := gptkHand("2C 3C 4C 2D 3D 4D 5D 2H 3H 4H 2S 3S 4S")
	menu, _ := gptkBidderMenu(NewAuction(0), 1)
	move, err := gptkDecide(t, 7, gptkAuctionView(1, hand, "", -1, -1, false), menu)
	if err != nil {
		t.Fatal(err)
	}
	bid, _ := move["bid"].(string)
	parsed, perr := ParseBid(bid)
	if perr != nil || parsed.Direction != Down {
		t.Fatalf("mão baixa: esperava um lance de nulos (N-), obtive %v", move)
	}
}

// A decisão é determinística para a mesma semente e vista.
func TestGPTKAuctionDeterministic(t *testing.T) {
	hand := gptkHand("AC KC QC 2C AD 5D 6D 2H 9H JH 3S 4S QS")
	menu, _ := gptkBidderMenu(NewAuction(0), 1)
	view := gptkAuctionView(1, hand, "", -1, -1, false)
	first, err := gptkDecide(t, 11, view, menu)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		again, err := gptkDecide(t, 11, view, menu)
		if err != nil || fmt.Sprint(again) != fmt.Sprint(first) {
			t.Fatalf("decisão instável: %v vs %v (%v)", first, again, err)
		}
	}
}

// O dono: oferta alta em mão fraca aceita-se; oferta baixa em mão forte recusa-se.
func TestGPTKOwnerAcceptsAHighPriceAndRefusesACheapOne(t *testing.T) {
	weak := gptkHand("2C 3C 4C 5C 2D 3D 4D 2H 3H 9H 2S 3S 7S")
	strong := gptkHand("AC KC QC JC 10C 9C AD KD QD AH KH AS KS")
	legal := map[string]any{"pass": true, "bid": []any{"1+"},
		"auction_decision": []any{"accept", "frustrado", "cartear", "nulos"}}

	move, err := gptkDecide(t, 3, gptkAuctionView(0, weak, "1+", 2, 0, false), legal)
	if err != nil {
		t.Fatal(err)
	}
	if got := move["auction_decision"]; got == "accept" {
		t.Fatalf("mão fraca com oferta 1+ (25 pts) não devia aceitar, obtive %v", move)
	}

	high := map[string]any{"pass": true, "bid": []any{"13+"},
		"auction_decision": []any{"accept", "frustrado", "cartear"}}
	move, err = gptkDecide(t, 3, gptkAuctionView(0, weak, "13+", 2, 0, true), high)
	if err != nil {
		t.Fatal(err)
	}
	if got := move["auction_decision"]; got != "accept" {
		t.Fatalf("mão fraca com oferta 13+ (325 pts) devia aceitar, obtive %v", move)
	}

	move, err = gptkDecide(t, 3, gptkAuctionView(0, strong, "1+", 2, 0, false), legal)
	if err != nil {
		t.Fatal(err)
	}
	if got := move["auction_decision"]; got == "accept" || got == "frustrado" {
		t.Fatalf("mão forte com oferta 1+ devia recusar e jogar, obtive %v", move)
	}
}

// #430: curto is a real outside option, even though the C has no such voice.
func TestGPTKOwnerIncludesCurto(t *testing.T) {
	bid := Bid{1, Up}
	voices, err := botGPTOwnerVoices(botGPTAuctionContext{standing: &bid}, map[string]any{
		"auction_decision": []any{"accept", "curto"},
	})
	if err != nil || len(voices) != 2 || voices[1].kind != voiceCurto {
		t.Fatalf("owner menu = %v, %v", voices, err)
	}
}

// Falha do bot = erro duro: nenhuma jogada legal como recurso silencioso.
func TestGPTKAuctionFailuresAreHardErrors(t *testing.T) {
	hand := gptkHand("AC KC QC 2C AD 5D 6D 2H 9H JH 3S 4S QS")
	menu, _ := gptkBidderMenu(NewAuction(0), 1)
	good := func() map[string]any { return gptkAuctionView(1, hand, "", -1, -1, false) }

	cases := map[string]func() (map[string]any, map[string]any){
		"sem mão": func() (map[string]any, map[string]any) {
			v := good()
			delete(v, "hand")
			return v, menu
		},
		"mão com 12 cartas": func() (map[string]any, map[string]any) {
			v := good()
			v["hand"] = cardsToAny(hand[:12])
			return v, menu
		},
		"sem bloco auction": func() (map[string]any, map[string]any) {
			v := good()
			delete(v, "auction")
			return v, menu
		},
		"histórico não vazio": func() (map[string]any, map[string]any) {
			v := good()
			v["history"] = []any{map[string]any{"lead": 0, "plays": []any{"2C", "3C", "4C", "5C"}}}
			return v, menu
		},
		"menu sem pass nem bid": func() (map[string]any, map[string]any) {
			return good(), map[string]any{}
		},
		"menu vazio": func() (map[string]any, map[string]any) {
			return good(), map[string]any{"pass": false, "bid": []any{}}
		},
		"lance ilegível": func() (map[string]any, map[string]any) {
			return good(), map[string]any{"pass": true, "bid": []any{"zz"}}
		},
		"dono sem auction_decision": func() (map[string]any, map[string]any) {
			v := gptkAuctionView(0, hand, "3+", 1, 0, false)
			return v, map[string]any{"pass": true, "bid": []any{"3+"}}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			view, legal := build()
			move, err := gptkDecide(t, 5, view, legal)
			if err == nil || move != nil {
				t.Fatalf("esperava erro duro, obtive move=%v err=%v", move, err)
			}
		})
	}
}

// h0/h1 mantêm o leilão partilhado: não passam pelo BotGPTK.
func TestGPTKAuctionDoesNotChangeSharedTiers(t *testing.T) {
	hand := gptkHand("AC KC QC 2C AD 5D 6D 2H 9H JH 3S 4S QS")
	menu, _ := gptkBidderMenu(NewAuction(0), 1)
	for _, tier := range []string{"h0", "h1"} {
		bot, err := NewBotProvider().NewBot(tier, 7)
		if err != nil {
			t.Fatal(err)
		}
		view := gptkAuctionView(1, hand, "", -1, -1, false)
		delete(view, "history") // o leilão partilhado nunca exigiu histórico
		if _, err := bot.Decide(view, menu); err != nil {
			t.Fatalf("%s: %v", tier, err)
		}
	}
}

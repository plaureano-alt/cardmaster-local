package live

import (
	"errors"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/sueca"
)

func TestBotMestreRejectsCrossGameTables(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameBridge, protocol.GameSueca} {
		t.Run(game, func(t *testing.T) {
			room, err := hub.NewHub().Create(game)
			if err != nil {
				t.Fatal(err)
			}
			s := New(room)
			bot, err := s.getBot(0, 0, sueca.BotTierMestre)
			if game == protocol.GameSueca {
				if err != nil || bot == nil {
					t.Fatalf("Sueca must instantiate bot_mestre: %v", err)
				}
			} else if !errors.Is(err, plugin.ErrUnknownTier) || bot != nil {
				t.Fatalf("%s accepted Sueca-only bot_mestre: bot=%v err=%v", game, bot, err)
			}
		})
	}
}

func TestBotMestreLiveDecisionsReachSuecaTable(t *testing.T) {
	room, err := hub.NewHub().Create(protocol.GameSueca)
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	s.UseBotTiers([]string{sueca.BotTierMestre, sueca.BotTierMestre, sueca.BotTierMestre, sueca.BotTierMestre})
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	if err := s.Step(); err != nil { // Bot dealer makes the pre-deal choice.
		t.Fatal(err)
	}
	for moves := 0; moves < sueca.DeckSize; moves++ {
		seat := s.sueca.Turn
		view, err := s.buildBotView(seat)
		if err != nil {
			t.Fatal(err)
		}
		legal, err := s.buildBotLegal(seat)
		if err != nil {
			t.Fatal(err)
		}
		bot, err := s.getBot(seat, s.hand, sueca.BotTierMestre)
		if err != nil {
			t.Fatal(err)
		}
		want, err := bot.Decide(view, legal)
		if err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		got := s.botMoveLocked(seat)
		if got.Play != want["play"] {
			s.mu.Unlock()
			t.Fatalf("host changed bot decision: got %q want %v", got.Play, want)
		}
		err = s.applySuecaPlayLocked(seat, got.Play)
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	if s.sueca.HandResult() == nil {
		t.Fatal("live hand did not finish")
	}
}

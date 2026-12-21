package sueca

import "testing"

// TestPacketDealChoice pins every packet and the exact turned card for every dealer.
func TestPacketDealChoice(t *testing.T) {
	for dealer := 0; dealer < Seats; dealer++ {
		for _, choice := range []string{"por_baixo", "por_cima"} {
			t.Run(choice+string(rune('0'+dealer)), func(t *testing.T) {
				table, _ := NewTable(dealer)
				deck := FullDeck()
				if err := table.StartHandWithChoice(deck, choice); err != nil {
					t.Fatal(err)
				}
				seen := map[Card]bool{}
				for packet := 0; packet < Seats; packet++ {
					// por baixo: right of dealer first, anticlockwise, dealer last.
					seat := (dealer - 1 - packet + Seats*2) % Seats
					if choice == "por_cima" {
						seat = (dealer - packet + Seats*2) % Seats // dealer first, anticlockwise
					}
					if len(table.Hands[seat]) != CardsPerSeat {
						t.Fatalf("seat %d: want ten-card packet, got %v", seat, table.Hands[seat])
					}
					for i, card := range table.Hands[seat] {
						want := deck[packet*CardsPerSeat+i]
						if card != want {
							t.Fatalf("%s dealer %d seat %d card %d = %s, want packet card %s", choice, dealer, seat, i, card, want)
						}
						if seen[card] {
							t.Fatalf("duplicate card %s", card)
						}
						seen[card] = true
					}
				}
				turned := deck[39]
				if choice == "por_cima" {
					turned = deck[0]
				}
				if table.TrumpCard != turned || table.Trump != turned.Suit {
					t.Fatalf("turned = %s/%s, want exactly %s", table.TrumpCard, table.Trump, turned)
				}
				owned := false
				for _, card := range table.Hands[dealer] {
					owned = owned || card == turned
				}
				if !owned || len(seen) != DeckSize || table.Leader != rightOf(dealer) || table.Turn != table.Leader {
					t.Fatal("dealer ownership, unique deck, or opening leader invariant failed")
				}
			})
		}
	}
}

// TestPorBaixoStartsAtDealerRight pins the first and last packet owners.
func TestPorBaixoStartsAtDealerRight(t *testing.T) {
	for dealer := 0; dealer < Seats; dealer++ {
		table, _ := NewTable(dealer)
		deck := FullDeck()
		if err := table.StartHandWithChoice(deck, PorBaixo); err != nil {
			t.Fatal(err)
		}
		if table.Hands[rightOf(dealer)][0] != deck[0] || table.Hands[dealer][CardsPerSeat-1] != deck[39] {
			t.Fatalf("dealer %d: packet 0 must go to dealer's right and deck[39] to dealer", dealer)
		}
	}
}

func TestStartHandDefaultsToPorBaixo(t *testing.T) {
	for dealer := 0; dealer < Seats; dealer++ {
		table, _ := NewTable(dealer)
		deck := FullDeck()
		if err := table.StartHand(deck); err != nil {
			t.Fatal(err)
		}
		for packet := 0; packet < Seats; packet++ {
			seat := (dealer - 1 - packet + Seats*2) % Seats
			for i, card := range table.Hands[seat] {
				if want := deck[packet*CardsPerSeat+i]; card != want {
					t.Fatalf("default dealer %d seat %d card %d = %s, want %s", dealer, seat, i, card, want)
				}
			}
		}
		if table.TrumpCard != deck[39] {
			t.Fatalf("default turned card = %s, want deck[39] = %s", table.TrumpCard, deck[39])
		}
	}
}

func TestInvalidDealChoiceDoesNotDeal(t *testing.T) {
	table, _ := NewTable(0)
	if err := table.StartHandWithChoice(FullDeck(), "other"); err == nil {
		t.Fatal("invalid choice accepted")
	}
	for _, hand := range table.Hands {
		if len(hand) != 0 {
			t.Fatal("invalid choice dealt cards")
		}
	}
}

package king

import (
	"fmt"
	"math/rand"
)

// Leilão do BotGPTK — porte fiel do «menu de vozes» do C de referência
// (external_bots/king-botgpt/kingbot.c, voice_value, L207-220).
//
// O C não tem um leilão próprio com regras: recebe do anfitrião um menu de
// vozes legais e escolhe a de maior valor esperado, simulando a mão inteira
// sobre mãos escondidas amostradas. Este ficheiro faz o mesmo no Go:
//
//	pass       o licitante em vigor compra; sem licitante, o dono fica com um
//	           contrato positivo
//	bid N±     compra-se a esse preço
//	accept     o licitante em vigor compra (voz do dono)
//	cartear    o dono recusa e fica com um contrato positivo (voz «refuse» do C)
//	nulos      o dono fica com nulos, sem pagamento
//	frustrado  liquidação imediata, 100 ao dono e 75 aos outros
//
// Limiares e desempates são os do C: o trunfo de quem compra é o naipe de
// maior sum(1 + índice_do_valor/13), empate C, D, H, S; a saída é a esquerda de
// quem comprou (ou do dono, se não houve compra); as mesmas mãos amostradas e
// as mesmas sementes de jogo servem todas as vozes, e uma voz só passa à frente
// da anterior se for estritamente melhor (1e-9), logo a primeira do menu ganha
// os empates. O C usa 128 amostras por omissão.
//
// Onde o Go difere do C, de propósito: o pagamento vem do motor
// (Table.Scores — preço cheio, unidades x (negativo ? 75 : 25), sem teto), a
// tabela de cartas é a de produção, e qualquer falha é um erro duro — nunca
// se devolve uma voz legal como recurso. As extensões Go modelam também
// «curto», sem trunfo e as alternativas do dono quando todos passam.

// botGPTAuctionSamples é o número de mãos escondidas por decisão (omissão do C).
const botGPTAuctionSamples = 128

type botGPTVoiceKind int

const (
	voicePass botGPTVoiceKind = iota
	voiceBid
	voiceAccept
	voiceRefuse
	voiceNulos
	voiceFrustrado
	voiceCurto
)

// botGPTVoice é uma resposta legal do menu e a jogada que a materializa.
type botGPTVoice struct {
	kind botGPTVoiceKind
	bid  Bid
	move map[string]any
}

// botGPTAuctionContext é o que o leilão deixa ver a este lugar.
type botGPTAuctionContext struct {
	you, dono int
	hand      []Card
	standing  *Bid // oferta em vigor, ou nil
	buyer     int  // licitante em vigor (-1 sem oferta)
	eightPlus bool // nulos deixa de ser alternativa após 8+
}

// decideAuctionBotGPT escolhe uma voz do menu legal por simulação. Falha com
// erro duro se a vista ou o menu não permitirem raciocinar.
func (b *botPlayer) decideAuctionBotGPT(v, l map[string]any) (map[string]any, error) {
	b.diag.decisions++
	move, err := b.auctionBotGPT(v, l)
	if err != nil {
		b.diag.viewFailures++
		b.diag.lastFailure = err.Error()
		return nil, fmt.Errorf("bot_gptk: leilão: %w", err)
	}
	return move, nil
}

func (b *botPlayer) auctionBotGPT(v, l map[string]any) (map[string]any, error) {
	you, ok := astraInt(v["you"], 0, NSeats-1)
	if !ok {
		return nil, fmt.Errorf("lugar inválido %v", v["you"])
	}
	declarer := -1
	if raw, present := v["declarer"]; present {
		if declarer, ok = astraInt(raw, -1, NSeats-1); !ok {
			return nil, fmt.Errorf("declarer inválido %v", raw)
		}
	}
	raw, ok := v["auction"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("vista sem bloco auction")
	}
	dono, ok := astraInt(raw["dono"], 0, NSeats-1)
	if !ok {
		return nil, fmt.Errorf("auction.dono inválido %v", raw["dono"])
	}
	hand, mask, err := astraCards(v["hand"])
	if err != nil || len(hand) != 13 {
		return nil, fmt.Errorf("mão inválida (%d cartas): %v", len(hand), err)
	}
	// No leilão ainda não se jogou nenhuma carta: um histórico não vazio é
	// uma vista incoerente, não algo a ignorar.
	if history, present := v["history"]; present && history != nil {
		if list, isList := history.([]any); !isList || len(list) != 0 {
			return nil, fmt.Errorf("histórico não vazio durante o leilão: %v", history)
		}
	}
	auction, err := astraAuctionState(raw, dono, you, declarer)
	if err != nil {
		return nil, err
	}
	evaluation := EvaluateBids(hand, DefaultBidPolicyWeights())
	if declarer == you {
		if move := ownerUltimatum(raw, l, hand); move != nil {
			return move, nil
		}
	} else if move := ultimatumResponse(raw, l, evaluation); move != nil {
		return move, nil
	}
	ctx := botGPTAuctionContext{you: you, dono: dono, hand: hand, buyer: -1, eightPlus: auction.EightPlusOffered}
	if auction.Best != nil {
		best := *auction.Best
		ctx.standing = &best
		ctx.buyer = *auction.Leader
	}

	var voices []botGPTVoice
	if declarer == you {
		voices, err = botGPTOwnerVoices(ctx, l)
	} else {
		voices, err = botGPTBidderVoices(ctx, l)
	}
	if err != nil {
		return nil, err
	}
	if len(voices) == 0 {
		return nil, errNoLegalBid
	}

	seed := mixSeed(b.seed, int64(mask)^int64(you+4*dono)<<52)
	if ctx.standing != nil {
		seed = mixSeed(seed, int64(ctx.standing.Points())*8+int64(ctx.buyer))
	}
	sums := make([]float64, len(voices))
	for sample := 0; sample < botGPTAuctionSamples; sample++ {
		dealSeed := mixSeed(seed, int64(sample+1)*2654435761)
		state := botGPTState{you: you, hand: hand, seen: map[string]bool{}}
		for _, c := range hand {
			state.seen[c.String()] = true
		}
		for seat := range state.left {
			state.left[seat] = 13
		}
		hands, ok := sampleBotGPTHands(state, rand.New(rand.NewSource(dealSeed)))
		if !ok {
			return nil, fmt.Errorf("nenhuma distribuição das cartas escondidas é possível")
		}
		for i, voice := range voices {
			// Números aleatórios comuns: todas as vozes jogam com a mesma semente.
			value, err := botGPTVoiceValue(ctx, voice, hands, rand.New(rand.NewSource(mixSeed(dealSeed, 114007148193231984))))
			if err != nil {
				return nil, fmt.Errorf("voz %v: %w", voice.move, err)
			}
			sums[i] += value
		}
	}
	best := 0
	for i := 1; i < len(voices); i++ {
		if sums[i] > sums[best]+1e-9 {
			best = i
		}
	}
	return voices[best].move, nil
}

// botGPTBidderVoices lista as vozes de um licitante: passar e cada degrau legal.
func botGPTBidderVoices(ctx botGPTAuctionContext, l map[string]any) ([]botGPTVoice, error) {
	pass, ok := l["pass"].(bool)
	bids, listed := l["bid"].([]any)
	if !ok || !listed {
		return nil, fmt.Errorf("menu legal sem pass/bid")
	}
	var voices []botGPTVoice
	if pass {
		voices = append(voices, botGPTVoice{kind: voicePass, move: map[string]any{"pass": true}})
	}
	for _, item := range bids {
		bid, err := astraBid(item)
		if err != nil {
			return nil, err
		}
		voices = append(voices, botGPTVoice{kind: voiceBid, bid: bid, move: map[string]any{"bid": bid.String()}})
	}
	return voices, nil
}

// botGPTOwnerVoices lista as vozes do dono ao fecho: aceitar, frustrado,
// cartear (recusar com positivo), nulos e curto (pedir mais ou retomar).
func botGPTOwnerVoices(ctx botGPTAuctionContext, l map[string]any) ([]botGPTVoice, error) {
	menu, ok := l["auction_decision"].([]any)
	if !ok {
		return nil, fmt.Errorf("o dono não recebeu o menu auction_decision")
	}
	var voices []botGPTVoice
	for _, item := range menu {
		name, _ := item.(string)
		voice := botGPTVoice{move: map[string]any{"auction_decision": name}}
		switch name {
		case "accept":
			if ctx.standing == nil {
				return nil, fmt.Errorf("accept sem oferta em vigor")
			}
			voice.kind = voiceAccept
		case "frustrado":
			voice.kind = voiceFrustrado
		case "cartear":
			voice.kind = voiceRefuse
		case "nulos":
			voice.kind = voiceNulos
		case "curto", "eight_or_nulos":
			voice.kind = voiceCurto
		default:
			return nil, fmt.Errorf("voz do dono desconhecida %v", item)
		}
		voices = append(voices, voice)
	}
	return voices, nil
}

// botGPTPreferredTrump é o trunfo de quem compra antes de declarar: o naipe de
// maior sum(1 + índice/13) (índice 0 para o 2), empate C, D, H, S (kingbot.c).
func botGPTPreferredTrump(hand []Card) Suit {
	best, bestValue := Clubs, -1.0
	for _, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		value := 0.0
		for _, c := range hand {
			if c.Suit == suit {
				value += 1.0 + float64(rankStrength[c.Rank]-2)/13.0
			}
		}
		if value > bestValue {
			best, bestValue = suit, value
		}
	}
	return best
}

// botGPTVoiceValue é o valor desta voz para o lugar que decide, numa mão
// escondida amostrada: pontos da mão jogada, mais ou menos o pagamento.
func botGPTVoiceValue(ctx botGPTAuctionContext, voice botGPTVoice, hands [][]Card, rng *rand.Rand) (float64, error) {
	// Curto conservatively values the owner's outside options if the bidder
	// passes. A later raise only improves the price we may accept. When all
	// pass, model the same choices from the owner's (not this bidder's) seat.
	if voice.kind == voiceCurto || voice.kind == voicePass && ctx.standing == nil {
		owner := ctx
		owner.you = ctx.dono
		choices := []botGPTVoiceKind{voiceFrustrado, voiceRefuse}
		if !ctx.eightPlus {
			choices = append(choices, voiceNulos)
		}
		seed := rng.Int63()
		best, value := -1.0, 0.0
		for _, kind := range choices {
			option := botGPTVoice{kind: kind}
			own, err := botGPTVoiceValue(owner, option, hands, rand.New(rand.NewSource(seed)))
			if err != nil {
				return 0, err
			}
			if own > best {
				best, value = own, own
				if ctx.you != owner.you {
					value, err = botGPTVoiceValue(ctx, option, hands, rand.New(rand.NewSource(seed)))
					if err != nil {
						return 0, err
					}
				}
			}
		}
		return value, nil
	}
	if voice.kind == voiceFrustrado {
		if ctx.you == ctx.dono {
			return 100, nil
		}
		return 75, nil
	}
	sold, down, buyer := false, false, ctx.dono
	var bid Bid
	switch voice.kind {
	case voiceBid:
		sold, buyer, bid = true, ctx.you, voice.bid
	case voicePass:
		if ctx.standing != nil {
			sold, buyer, bid = true, ctx.buyer, *ctx.standing
		}
	case voiceAccept:
		sold, buyer, bid = true, ctx.buyer, *ctx.standing
	case voiceNulos:
		down = true
	}
	if sold {
		down = bid.Direction == Down
	}

	table := &Table{
		Hands:       cloneHands(hands),
		Contract:    FestaUp,
		Beneficiado: ctx.dono,
		Leader:      (ctx.dono + 1) % NSeats,
	}
	kind := botGPTUp
	if down {
		table.Contract, kind = FestaDown, botGPTDown
	} else {
		menu := []map[string]any{
			{"trump": "C"}, {"trump": "D"}, {"trump": "H"}, {"trump": "S"},
			{"trump": nil, "first_leader": "self"}, {"trump": nil, "first_leader": "left"},
		}
		declaration := botGPTDeclarationChoice(hands[buyer], menu)
		if suit, ok := declaration["trump"].(string); ok {
			trump := Suit(suit)
			table.Trump = &trump
		} else {
			table.Contract = FestaNoTrump
		}
		table.Leader = (buyer + 1) % NSeats
		if declaration["first_leader"] == "self" {
			table.Leader = buyer
		}
	}
	if sold {
		table.AuctionResult = &AuctionResult{Owner: buyer, Buyer: &buyer, Bid: &bid}
		if down {
			table.Leader = (buyer + 1) % NSeats
		}
	}
	for len(table.Tricks) < 13 {
		seat := table.TurnSeat()
		legal, err := table.LegalMoves(seat)
		if err != nil || len(legal) == 0 {
			return 0, fmt.Errorf("o motor recusou a simulação do lugar %d: %v", seat, err)
		}
		if err := table.playCard(seat, chooseBotGPTPolicyCard(table, seat, legal, kind, rng)); err != nil {
			return 0, err
		}
	}
	return float64(table.Scores()[ctx.you]), nil
}

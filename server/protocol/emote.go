package protocol

// TEmote is the transient quick-chat frame in both directions (§3/§4).
const TEmote = "emote"

// Emote carries a frozen code, never localized display text. Seat is supplied
// by the server from the socket binding, never trusted from a client frame.
type Emote struct {
	Envelope
	Seat  int    `json:"seat"`
	Emote string `json:"emote"`
}

// Type names the message for Encode.
func (Emote) Type() string { return TEmote }

// ValidEmote accepts exactly the eight codes frozen in protocol v0.2.
func ValidEmote(code string) bool {
	switch code {
	case "palmas", "boa", "eh_la", "a_rir", "ufa", "hum", "toma", "desculpa":
		return true
	default:
		return false
	}
}

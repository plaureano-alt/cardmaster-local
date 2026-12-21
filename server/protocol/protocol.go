// Package protocol is the v0 wire contract of CardMaster (docs/protocol-v0.md):
// message names, error codes and the JSON envelope codec.  It carries shapes
// only — no transport, no networking, no game logic.
//
// # Envelope design (flattened — one design, deliberately)
//
// Every message on the wire is a single flat JSON object holding the envelope
// keys next to the payload keys:
//
//	{"v":0,"t":"bid_placed","seat":2,"bid":"3+"}
//
// NOT {"v":0,"t":"bid_placed","body":{...}}.  Each message struct therefore
// embeds Envelope (which supplies the "v"/"t" fields on decode) and declares a
// Type() string method naming its "t" value.
//
// Encode(v any) accepts either such a message struct (its Type() method
// supplies "t") or the wrapper Msg{Type, Body} for ad-hoc/forward-compat
// messages whose payload is a map or an already-encoded fragment.  Encode
// always stamps "v":0 and overwrites any "v"/"t" the body happens to carry.
//
// Game-opaque fields (state.legal, auction_state.current_bid,
// auction_state.your_legal_bids, hand_started.target, scoresheet rows, ...) are
// json.RawMessage: the protocol layer passes them through untouched, since the
// game plugin owns their shape.
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
)

// Sentinel errors of the envelope codec.  Callers branch with errors.Is.
var (
	// ErrVersion is returned when "v" is absent or not Version.
	ErrVersion = errors.New("protocol: unsupported envelope version")
	// ErrMissingType is returned when "t" is absent or empty.
	ErrMissingType = errors.New("protocol: missing or empty message type")
	// ErrMalformed is returned when the bytes are not a JSON object.
	ErrMalformed = errors.New("protocol: malformed envelope")
	// ErrUnknownType is returned by Decode for a "t" this package does not know.
	ErrUnknownType = errors.New("protocol: unknown message type")
	// ErrNotMessage is returned by Encode for a value that is neither a message
	// struct (no Type() method) nor a Msg wrapper.
	ErrNotMessage = errors.New("protocol: value is not a message")
)

// Envelope is the two keys every message carries.  Message structs embed it, so
// decoding a message also fills V and T.
type Envelope struct {
	V int    `json:"v"`
	T string `json:"t"`
}

// DecodeType peeks at the envelope of a raw frame: it validates "v" and "t"
// without touching the payload.  It rejects v != Version with ErrVersion and a
// missing/empty "t" with ErrMissingType.
func DecodeType(raw []byte) (Envelope, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Envelope{}, fmt.Errorf("%w: %v", ErrMalformed, err)
	}
	rawV, ok := fields["v"]
	if !ok {
		return Envelope{}, fmt.Errorf("%w: missing \"v\" (expected %d)", ErrVersion, Version)
	}
	var version int
	if err := json.Unmarshal(rawV, &version); err != nil {
		return Envelope{}, fmt.Errorf("%w: \"v\" is not an integer (%s)", ErrVersion, rawV)
	}
	if version != Version {
		return Envelope{}, fmt.Errorf("%w: got v=%d, expected %d", ErrVersion, version, Version)
	}
	rawT, ok := fields["t"]
	if !ok {
		return Envelope{}, fmt.Errorf("%w: \"t\" is absent", ErrMissingType)
	}
	var name string
	if err := json.Unmarshal(rawT, &name); err != nil {
		return Envelope{}, fmt.Errorf("%w: \"t\" is not a string (%s)", ErrMissingType, rawT)
	}
	if name == "" {
		return Envelope{}, fmt.Errorf("%w: \"t\" is empty", ErrMissingType)
	}
	return Envelope{V: version, T: name}, nil
}

// Typer is implemented by every message struct in this package: it names the
// "t" value Encode must stamp.
type Typer interface {
	Type() string
}

// Msg wraps an arbitrary payload with an explicit message type, for callers
// that have no message struct (forward-compat probes, tests).  Body may be a
// struct, a map or a json.RawMessage; nil Body means a payload-less message.
type Msg struct {
	Type string
	Body any
}

// Encode marshals a message to its flat v0 envelope form.  v is either a
// message struct from this package (Type() names "t") or a Msg wrapper.  "v" is
// always stamped with Version and "t" with the message's type, overwriting
// whatever the body carried.
func Encode(v any) ([]byte, error) {
	var (
		body any
		name string
	)
	switch m := v.(type) {
	case Msg:
		body, name = m.Body, m.Type
	case *Msg:
		if m == nil {
			return nil, fmt.Errorf("%w: nil *Msg", ErrNotMessage)
		}
		body, name = m.Body, m.Type
	case nil:
		return nil, fmt.Errorf("%w: nil", ErrNotMessage)
	default:
		typer, ok := v.(Typer)
		if !ok {
			return nil, fmt.Errorf("%w: %T has no Type() method", ErrNotMessage, v)
		}
		body, name = v, typer.Type()
	}
	if name == "" {
		return nil, fmt.Errorf("%w: Encode was given an empty type", ErrMissingType)
	}
	fields := map[string]json.RawMessage{}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		if string(raw) != "null" {
			if err := json.Unmarshal(raw, &fields); err != nil {
				return nil, fmt.Errorf("%w: %T payload is not a JSON object", ErrNotMessage, body)
			}
		}
	}
	fields["v"] = json.RawMessage(fmt.Sprintf("%d", Version))
	t, err := json.Marshal(name)
	if err != nil {
		return nil, err
	}
	fields["t"] = t
	return json.Marshal(fields)
}

// Decode validates the envelope and unmarshals the payload into the struct
// registered for its "t".  Unknown types yield ErrUnknownType; the payload is
// never partially applied to a wrong struct.
func Decode(raw []byte) (any, error) {
	env, err := DecodeType(raw)
	if err != nil {
		return nil, err
	}
	factory, ok := messageFactory[env.T]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownType, env.T)
	}
	msg := factory()
	if err := json.Unmarshal(raw, msg); err != nil {
		return nil, fmt.Errorf("%w: %q payload: %v", ErrMalformed, env.T, err)
	}
	return msg, nil
}

// messageFactory maps a "t" name to a fresh pointer to its struct.
var messageFactory = map[string]func() any{
	TRoomCreate:        func() any { return &RoomCreate{} },
	TRoomStart:         func() any { return &RoomStart{} },
	TRoomList:          func() any { return &RoomList{} },
	TReqLeaderboard:    func() any { return &ReqLeaderboard{} },
	TRoomRename:        func() any { return &RoomRename{} },
	TSetNick:           func() any { return &SetNick{} },
	TRoomVisibility:    func() any { return &RoomVisibility{} },
	TSeatMode:          func() any { return &SeatMode{} },
	TRooms:             func() any { return &Rooms{} },
	TLeaderboard:       func() any { return &Leaderboard{} },
	TCreate:            func() any { return &Create{} },
	TJoin:              func() any { return &Join{} },
	TResume:            func() any { return &Resume{} },
	TLeave:             func() any { return &Leave{} },
	TObserve:           func() any { return &Observe{} },
	TAction:            func() any { return &Action{} },
	TPresentationDone:  func() any { return &PresentationDone{} },
	TEmote:             func() any { return &Emote{} },
	TReqScoresheet:     func() any { return &ReqScoresheet{} },
	TRoom:              func() any { return &Room{} },
	TSeatAssigned:      func() any { return &SeatAssigned{} },
	TSeatState:         func() any { return &SeatState{} },
	TSeatRescued:       func() any { return &SeatRescued{} },
	TState:             func() any { return &State{} },
	THandStarted:       func() any { return &HandStarted{} },
	TAuctionState:      func() any { return &AuctionState{} },
	TBidPlaced:         func() any { return &BidPlaced{} },
	TBidPassed:         func() any { return &BidPassed{} },
	TAuctionCurto:      func() any { return &AuctionCurto{} },
	TAuctionClosed:     func() any { return &AuctionClosed{} },
	TTrumpChosen:       func() any { return &TrumpChosen{} },
	TTrickPlayed:       func() any { return &TrickPlayed{} },
	TTrickWon:          func() any { return &TrickWon{} },
	TBoardRevealed:     func() any { return &BoardRevealed{} },
	THandHistoryAppend: func() any { return &HandHistoryAppend{} },
	TScoresheet:        func() any { return &Scoresheet{} },
	THandEnded:         func() any { return &HandEnded{} },
	THandOver:          func() any { return &HandOver{} },
	TGameOver:          func() any { return &GameOver{} },
	TRematchPrompt:     func() any { return &RematchPrompt{} },
	TClaimProposed:     func() any { return &ClaimProposed{} },
	TClaimResolved:     func() any { return &ClaimResolved{} },
	TRematchAnswer:     func() any { return &RematchAnswer{} },
	TError:             func() any { return &Error{} },
}

// MessageTypes returns every "t" name this protocol defines (client→server
// first, then server→client).
func MessageTypes() []string {
	return append(append([]string(nil), clientToServer...), serverToClient...)
}

// ErrorCodes returns every error code of docs/protocol-v0.md §5.
func ErrorCodes() []string {
	return append([]string(nil), errorCodes...)
}

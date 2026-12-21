package hub

import (
	"errors"
	"fmt"

	"cardmaster-local/server/protocol"
)

// Hub-level typed errors.  Each maps to one §5 wire error code, exposed by
// ErrorCode so the transport layer can answer without importing game code.
var (
	// ErrRoomFull is returned by Join when every seat is taken (§5 room_full).
	ErrRoomFull = errors.New("hub: room full")
	// ErrNoRoom is returned by Room/Delete/Resume for an unknown code (§5 no_room).
	ErrNoRoom = errors.New("hub: no such room")
	// ErrBadCode is returned when a room code is malformed (§5 bad_code).
	ErrBadCode = errors.New("hub: bad room code")
	// ErrSeatTaken is returned when a token no longer owns a live seat, e.g.
	// after bot rescue (§5 seat_taken).
	ErrSeatTaken = errors.New("hub: seat taken")
	// ErrAlreadyInRoom is returned when one connection joins twice (§5
	// already_in_room).
	ErrAlreadyInRoom = errors.New("hub: already in room")
	// ErrUnknownGame is returned by Create for a game id nothing registered.
	ErrUnknownGame = errors.New("hub: unknown game")
	// ErrBadSeatCount is returned for a seat count outside 1..MaxSeats.
	ErrBadSeatCount = errors.New("hub: bad seat count")
)

// MaxSeats caps the seat vector the hub will mint (King needs 4; the protocol
// has no larger game in sight).
const MaxSeats = 16

// ErrorCode maps a hub error to its protocol §5 error code, or "" when the
// error is not one of the hub's own sentinels.
func ErrorCode(err error) string {
	var lobby *LobbyError
	if errors.As(err, &lobby) {
		return lobby.Code
	}
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrRoomFull):
		return protocol.ErrCodeRoomFull
	case errors.Is(err, ErrNoRoom):
		return protocol.ErrCodeNoRoom
	case errors.Is(err, ErrBadCode):
		return protocol.ErrCodeBadCode
	case errors.Is(err, ErrSeatTaken):
		return protocol.ErrCodeSeatTaken
	case errors.Is(err, ErrAlreadyInRoom):
		return protocol.ErrCodeAlreadyInRoom
	case errors.Is(err, ErrUnknownGame):
		return protocol.ErrCodeUnknownType
	case errors.Is(err, ErrBadSeatCount):
		return protocol.ErrCodeBadCode
	default:
		return ""
	}
}

// Errorf wraps one of the sentinel errors while keeping errors.Is and
// ErrorCode working: Errorf("%w: %s", ErrNoRoom, code).
func Errorf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

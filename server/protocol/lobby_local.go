
package protocol

// RoomCreate opens a waiting table. Nil Name means no custom title.
type RoomCreate struct {
	Envelope
	Game      string     `json:"game"`
	Nick      string     `json:"nick,omitempty"`
	Anonymous bool       `json:"anonymous,omitempty"`
	Name      *string    `json:"name,omitempty"`
	Private   bool       `json:"private,omitempty"`
	Bots      int        `json:"bots,omitempty"`
	SeatPlan  []SeatPlan `json:"seat_plan,omitempty"`
}

func (RoomCreate) Type() string { return TRoomCreate }

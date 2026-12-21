// Additive v0.3 waiting-table messages (docs/protocol-v0.md §3–§4).
package protocol

const (
	TRoomCreate     = "room_create"
	TRoomStart      = "room_start"
	TRoomList       = "room_list"
	TReqLeaderboard = "req_leaderboard"
	TRoomRename     = "room_rename"
	TSetNick        = "set_nick"
	TRoomVisibility = "room_visibility"
	TSeatMode       = "seat_mode"
	TRooms          = "rooms"
	TLeaderboard    = "leaderboard"
)

// SeatPlan reserves an indexed seat and optionally selects its implemented bot tier.
type SeatPlan struct {
	Seat       int    `json:"seat"`
	Mode       string `json:"mode"`
	Difficulty string `json:"difficulty,omitempty"`
}

// RoomStart atomically freezes the lobby roster and starts the first hand.
type RoomStart struct {
	Envelope
	FillBots *bool `json:"fill_bots,omitempty"`
}

func (RoomStart) Type() string { return TRoomStart }

// RoomList queries one creation-ordered page of public waiting tables.
type RoomList struct {
	Envelope
	After     string `json:"after,omitempty"`
	Limit     *int   `json:"limit,omitempty"`
	Anonymous bool   `json:"anonymous,omitempty"`
}

func (RoomList) Type() string { return TRoomList }

// ReqLeaderboard queries one game's top-10 leaderboard.
type ReqLeaderboard struct {
	Envelope
	Game      string `json:"game,omitempty"`
	Anonymous bool   `json:"anonymous,omitempty"`
}

func (ReqLeaderboard) Type() string { return TReqLeaderboard }

// SetNick requests a new identity for the sender's waiting-room occupation.
type SetNick struct {
	Envelope
	Nick string `json:"nick"`
}

func (SetNick) Type() string { return TSetNick }

// RoomRename changes the custom table title.
type RoomRename struct {
	Envelope
	Name string `json:"name"`
}

func (RoomRename) Type() string { return TRoomRename }

// RoomVisibility changes whether a waiting table is public.
type RoomVisibility struct {
	Envelope
	Private bool `json:"private"`
}

func (RoomVisibility) Type() string { return TRoomVisibility }

// SeatMode reserves an empty seat for a human or bot.
type SeatMode struct {
	Envelope
	Seat       int    `json:"seat"`
	Mode       string `json:"mode"`
	Difficulty string `json:"difficulty,omitempty"`
}

func (SeatMode) Type() string { return TSeatMode }

// RoomSummary is public waiting-table metadata, never a private seat view.
type RoomSummary struct {
	Code         string     `json:"code"`
	Game         string     `json:"game"`
	Stage        string     `json:"stage,omitempty"` // Same registry as Room; unknown stages are omitted.
	Name         string     `json:"name,omitempty"`
	Used         int        `json:"used"`
	Total        int        `json:"total"`
	Host         string     `json:"host,omitempty"`
	Created      int64      `json:"created"`
	Difficulty   string     `json:"difficulty,omitempty"`
	Difficulties []string   `json:"difficulties,omitempty"`
	Participants []SeatInfo `json:"participants,omitempty"`
}

// Rooms answers RoomList; Next is absent on the last page.
type Rooms struct {
	Envelope
	Rooms []RoomSummary `json:"rooms"`
	Next  string        `json:"next,omitempty"`
}

func (Rooms) Type() string { return TRooms }

// LeaderboardEntry is one ranked participant row.
type LeaderboardEntry struct {
	Rank int    `json:"rank"`
	Key  string `json:"key"`
	// DisplayNick is the registered human label, not an identity key. Missing
	// labels must be rendered with a localized fallback, never the account ID.
	DisplayNick string  `json:"display_nick,omitempty"`
	Difficulty  string  `json:"difficulty,omitempty"`
	Rating      float64 `json:"rating"`
	GamesPlayed int     `json:"games_played"`
	// Level mirrors SeatInfo.Level for bot rows: 1 = weakest rung in the
	// game's live bot ladder. Humans carry 0 (no rung).
	Level int `json:"level,omitempty"`
	// Owned is viewer-specific bot ownership, resolved from stable account IDs.
	Owned bool `json:"owned,omitempty"`
}

// Leaderboard answers ReqLeaderboard.
type Leaderboard struct {
	Envelope
	Game     string             `json:"game"`
	Rows     []LeaderboardEntry `json:"rows"`
	CachedAt string             `json:"cached_at,omitempty"`
	Total    int                `json:"total,omitempty"` // full ranking size, including bots
	// Me is the asker's own rating key when the socket is logged in and ranked
	// in this game; clients highlight that row. Absent otherwise.
	Me string `json:"me,omitempty"`
	// Window is the sorted union of +/-2 neighbourhoods around
	// the account and its bots outside the top ten. Ranks are absolute and can
	// contain gaps. Top-ten targets never create an extra window.
	Window []LeaderboardEntry `json:"window,omitempty"`
}

func (Leaderboard) Type() string { return TLeaderboard }

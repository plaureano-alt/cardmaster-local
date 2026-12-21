// Tests for the protocol v0.2 display-name surface (docs/protocol-v0.md §3
// `nick`, §4 `names`; design/shell-v0.md D4 amended 2026-11-16).
//
// The law under test: a nick is OPTIONAL, it is sanitized server-side (trim,
// strip control chars, collapse whitespace runs, truncate to 24 RUNES — in that
// order), it belongs to the SEAT so a resume of the same token keeps it, and it
// reaches everyone as a `names` map keyed by decimal seat index — on the `room`
// roster AND on every `state` snapshot, for seats and for observers alike.  The
// negative controls matter as much as the positive ones: a seat that sends no
// nick gets NO entry (the client names it, i18n I1), a nick that sanitizes to
// empty is the same state as no nick, and this layer never invents, dedupes or
// rewrites a name.  The owner's impersonation rule (2026-11-25: "ensure no one
// can pretend to be my registered user") lives ABOVE this layer: the transport
// resolves clashes before handing a name over, using live.UniqueNick and the
// seat policy in cmd/cardmasterd/ws.go.
//
// Wire tests reuse the live socket pairs of grace_test.go, so the assertions
// run on encoded frames — what a client actually parses — not on Go values.
package live

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

// TestSanitizeNickPinsTheFourRules is the sanitizer table: one row per rule of
// §3 plus the i18n pins (accents and emoji cost one rune, never three bytes).
// The rule order is the §3 order: control characters are DELETED (a newline
// inside a word joins the word, it does not become a space), and only after
// that do whitespace runs collapse.
func TestSanitizeNickPinsTheFourRules(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", "Sardinha", "Sardinha"},
		{"trim", "   Alfazema\t", "Alfazema"},
		{"collapse runs", "Maria   do\t\t Carmo", "Maria do Carmo"},
		{"collapse across a control char", "a \t b", "a b"},
		{"control chars deleted", "Sar\r\ndinha\x00\x07", "Sardinha"},
		{"only control chars", "\x00\x01\r\n", ""},
		{"only spaces", "   ", ""},
		{"empty", "", ""},
		{"accents are one rune each", "Coração", "Coração"},
		{"emoji are one rune each", "⚽⚽⚽", "⚽⚽⚽"},
		{"truncate to 24 runes", strings.Repeat("a", 30), strings.Repeat("a", MaxNickRunes)},
		{"truncate counts runes not bytes", strings.Repeat("ã", 30), strings.Repeat("ã", MaxNickRunes)},
		{"truncate after collapsing", "  a  " + strings.Repeat("b", 40) + "  ", "a " + strings.Repeat("b", MaxNickRunes-2)},
		{"truncate drops a trailing space", strings.Repeat("a", MaxNickRunes) + " b", strings.Repeat("a", MaxNickRunes)},
	}
	for _, tc := range cases {
		got := SanitizeNick(tc.raw)
		if got != tc.want {
			t.Errorf("SanitizeNick(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if n := len([]rune(got)); n > MaxNickRunes {
			t.Errorf("SanitizeNick(%q) = %q, %d runes over the cap of %d", tc.raw, got, n, MaxNickRunes)
		}
	}
	if MaxNickRunes != 24 {
		t.Fatalf("MaxNickRunes = %d, §3 pins 24", MaxNickRunes)
	}
}

// TestNickOnJoinReachesRoomAndStateOfEverySeat is the §3/§4 e2e pin over live
// sockets: take a seat, set a dirty nick, and every seat's `room` re-push and
// every seat's `state` snapshot carry the sanitized map.  The negative controls
// are the nameless table before the nick and the second joiner, who sends none:
// no `names` key, and no entry — not an empty string, not a fallback name.
func TestNickOnJoinReachesRoomAndStateOfEverySeat(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	sock := newSockets(t, 2)

	seat, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	// The join pushed seat_assigned + seat_state + room, and that roster is
	// still the v0 shape: nobody on this table has a nick, so no `names` key.
	if _, raw, ok := namesInFrame(t, sock.clients[0], protocol.TRoom); ok {
		t.Fatalf("a nameless table carries a `names` key: %s", raw)
	}

	if _, err := s.SetNick(seat.Index, "  Sardinha\x00  the  2nd \t"); err != nil {
		t.Fatalf("SetNick: %v", err)
	}
	if got := s.Nick(seat.Index); got != "Sardinha the 2nd" {
		t.Fatalf("stored nick = %q, want %q", got, "Sardinha the 2nd")
	}

	// The named seat sees the roster re-push carrying the map.
	names, raw := namedFrame(t, sock.clients[0], protocol.TRoom)
	if len(names) != 1 || names[seatKey(seat.Index)] != "Sardinha the 2nd" {
		t.Fatalf("room names = %v, want only seat %d named: %s", names, seat.Index, raw)
	}

	// A second seat joins WITHOUT a nick: it adds no entry at all.
	other, _, err := room.Join(4, sock.serverConns[1])
	if err != nil {
		t.Fatalf("Join witness: %v", err)
	}
	if got := s.Nick(other.Index); got != "" {
		t.Fatalf("nick of a seat that never sent one = %q, want absent", got)
	}
	if names := s.Names(); len(names) != 1 {
		t.Fatalf("names map = %v, want exactly seat %d", names, seat.Index)
	}

	// Every snapshot carries the same map, and the unnamed seat's snapshot
	// carries no entry for itself (the client falls back to its persona).
	if err := s.SendStates(); err != nil {
		t.Fatalf("SendStates: %v", err)
	}
	for i, c := range sock.clients {
		got, raw, ok := namesInFrame(t, c, protocol.TState)
		if !ok {
			t.Fatalf("seat %d's state frame carries no `names` map: %s", i, raw)
		}
		if len(got) != 1 || got[seatKey(seat.Index)] != "Sardinha the 2nd" {
			t.Fatalf("state names = %v, want only seat %d named: %s", got, seat.Index, raw)
		}
		if _, self := got[seatKey(other.Index)]; self {
			t.Fatalf("unnamed seat %d got a `names` entry: %s", other.Index, raw)
		}
	}
}

// TestSetNickPushesRosterThenSnapshotsInOrder pins the DELIVERY ORDER of a name
// change, which is what makes the v0.2 wire deterministic instead of lucky: the
// roster re-push goes first and every seat's snapshot follows it, on the session
// event log AND on the socket frames.  Without the snapshot push behind the
// roster, a seat would read a names-carrying room while its own state still
// showed the old table, and the next names-carrying state would only land at the
// next phase event (a bid, a trick) — a client cannot render a name it has not
// been told, and a test would be racing the clock.  The nameless seat is the
// negative control: its snapshot rides along, but carries no entry for itself.
func TestSetNickPushesRosterThenSnapshotsInOrder(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	sock := newSockets(t, 2)

	named, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	quiet, _, err := room.Join(4, sock.serverConns[1])
	if err != nil {
		t.Fatalf("Join witness: %v", err)
	}

	// The log is cleared so the sequence below is ONLY the name change.
	s.ResetEvents()
	if _, err := s.SetNick(named.Index, "Sardinha"); err != nil {
		t.Fatalf("SetNick: %v", err)
	}

	// Recorded order: one roster, then one snapshot per seat of the table.
	want := []string{protocol.TRoom}
	for seat := 0; seat < Seats; seat++ {
		want = append(want, protocol.TState)
	}
	if got := s.Types(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SetNick emitted %v, want the roster then one snapshot per seat %v", got, want)
	}
	for _, e := range s.Events() {
		if e.Type != protocol.TState {
			continue
		}
		st, ok := e.Payload.(protocol.State)
		if !ok {
			t.Fatalf("recorded state payload is %T", e.Payload)
		}
		if st.Names[seatKey(named.Index)] != "Sardinha" {
			t.Fatalf("seat %d's snapshot names = %v, want seat %d = Sardinha", e.Seat, st.Names, named.Index)
		}
		if _, extra := st.Names[seatKey(quiet.Index)]; extra {
			t.Fatalf("seat %d's snapshot names a seat that never sent one: %v", e.Seat, st.Names)
		}
	}

	// On the wire, per socket: the frame right AFTER the names-carrying roster
	// is a names-carrying snapshot.  Frames reach one socket in write order, so
	// this is the order a client actually parses — no phase event needed.
	for i, c := range sock.clients {
		var roster map[string]string
		for frame := 0; frame < 24 && roster == nil; frame++ {
			raw, env := nextFrame(t, c)
			if env.T != protocol.TRoom {
				continue
			}
			if names := namesOf(t, raw); names[seatKey(named.Index)] == "Sardinha" {
				roster = names
			}
		}
		if roster == nil {
			t.Fatalf("socket %d never got a names-carrying roster", i)
		}
		raw, env := nextFrame(t, c)
		if env.T != protocol.TState {
			t.Fatalf("the frame after the names-carrying roster on socket %d is %s, want state: %s", i, env.T, raw)
		}
		if names := namesOf(t, raw); names[seatKey(named.Index)] != "Sardinha" {
			t.Fatalf("the snapshot right after the roster on socket %d carries %v, want seat %d = Sardinha: %s",
				i, names, named.Index, raw)
		}
	}
}

// TestNickSurvivesResumeAndDiesOnLeave pins the seat-not-socket ownership: the
// token keeps the name across a reconnect (which is exactly why §3 `resume`
// needs no nick field), while a leave clears it so the next holder of that seat
// is nameless again.
func TestNickSurvivesResumeAndDiesOnLeave(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	sock := newSockets(t, 2)

	seat, token, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if _, err := s.SetNick(seat.Index, "Azulejo"); err != nil {
		t.Fatalf("SetNick: %v", err)
	}

	room.Detach(seat)
	if _, err := room.Resume(token, sock.serverConns[1]); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if got := s.Nick(seat.Index); got != "Azulejo" {
		t.Fatalf("nick after resume = %q, want it to survive the same token", got)
	}
	if err := s.SendStates(); err != nil {
		t.Fatalf("SendStates: %v", err)
	}
	names, raw, ok := namesInFrame(t, sock.clients[1], protocol.TState)
	if !ok || names[seatKey(seat.Index)] != "Azulejo" {
		t.Fatalf("resumed snapshot names = %v (present=%v), want seat %d = Azulejo: %s",
			names, ok, seat.Index, raw)
	}

	// A leave releases the seat, and with it the name: a stranger taking that
	// seat must never wear it.
	if err := room.Leave(seat); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	// The hub half of a leave only changes the seat vector; the session half is
	// the release the server performs when it sees the seat go bot/gone
	// (cmd/cardmasterd/server.go onEvent -> release), so the test drives both
	// halves exactly as the daemon does.
	if err := s.ReleaseSeat(seat.Index); err != nil {
		t.Fatalf("ReleaseSeat: %v", err)
	}
	if got := s.Nick(seat.Index); got != "" {
		t.Fatalf("nick after leave = %q, want cleared", got)
	}
	if names := s.Names(); names != nil {
		t.Fatalf("names map after the only named seat left = %v, want absent", names)
	}
	fresh, _, err := room.Join(4, nil)
	if err != nil {
		t.Fatalf("Join fresh seat: %v", err)
	}
	if fresh.Index != seat.Index {
		t.Fatalf("fresh join took seat %d, want the released seat %d", fresh.Index, seat.Index)
	}
	if names := s.Names(); names != nil {
		t.Fatalf("names map for a nameless table = %v, want absent", names)
	}
}

// TestDuplicateNicksAreBothKept pins that the server has no name policy: two
// seats calling themselves Sardinha are two entries of the map, and the map
// never rewrites, numbers or drops either one.
func TestDuplicateNicksAreBothKept(t *testing.T) {
	s := newTestTable(t)
	for seat := 0; seat < 2; seat++ {
		if _, err := s.SetNick(seat, "Sardinha"); err != nil {
			t.Fatalf("SetNick(%d): %v", seat, err)
		}
	}
	names := s.Names()
	if len(names) != 2 {
		t.Fatalf("names = %v, want two entries", names)
	}
	for seat := 0; seat < 2; seat++ {
		if names[seatKey(seat)] != "Sardinha" {
			t.Fatalf("names[%q] = %q, want Sardinha", seatKey(seat), names[seatKey(seat)])
		}
	}
	// The unnamed seats are absent, not empty: the client names them (I1).
	for seat := 2; seat < Seats; seat++ {
		if _, ok := names[seatKey(seat)]; ok {
			t.Fatalf("seat %d has a `names` entry although it never sent a nick", seat)
		}
	}
	// Keys are decimal seat indices, so the client can index them directly.
	raw, err := json.Marshal(names)
	if err != nil {
		t.Fatalf("marshal names: %v", err)
	}
	if want := `{"0":"Sardinha","1":"Sardinha"}`; string(raw) != want {
		t.Fatalf("names wire shape = %s, want %s", raw, want)
	}
}

// TestUniqueNickAppendsTheSmallestNumber pins the pure clash resolver the
// transport uses (owner decision 2026-11-25: two anonymous seats, or an
// anonymous seat and a registered account's reserved label, never both wear the
// same name — and nobody gets an error frame, Paulo silently becomes Paulo2).
// The rules: a free name is returned untouched (no suffix, no rewrite); a taken
// name gets the SMALLEST decimal suffix from 2 upward that is free; the result
// always fits MaxNickRunes, the suffix costing slots and the base being cut in
// runes (i18n I4); "X1" is never produced, because "1" would read as a second
// choice the user did not make.
func TestUniqueNickAppendsTheSmallestNumber(t *testing.T) {
	taken := func(names map[string]bool) func(string) bool {
		return func(name string) bool { return names[name] }
	}
	if got := UniqueNick("Ana", taken(map[string]bool{"Beatriz": true})); got != "Ana" {
		t.Fatalf("free name became %q, must stay untouched", got)
	}
	if got := UniqueNick("Ana", taken(map[string]bool{"Ana": true})); got != "Ana2" {
		t.Fatalf("taken name became %q, want Ana2 (smallest suffix, never Ana1)", got)
	}
	if got := UniqueNick("Ana", taken(map[string]bool{"Ana": true, "Ana2": true, "Ana3": true})); got != "Ana4" {
		t.Fatalf("chain became %q, want Ana4", got)
	}
	if got := UniqueNick("Ana", taken(map[string]bool{"Ana": true, "Ana2": true, "Ana3": true, "Ana4": true, "Ana5": true, "Ana6": true, "Ana7": true, "Ana8": true, "Ana9": true})); got != "Ana10" {
		t.Fatalf("past single digits became %q, want Ana10", got)
	}

	// The cap holds with the suffix inside it: a full 24-rune clash loses one
	// rune of BASE to make room for the number, in runes not bytes.
	full := strings.Repeat("ã", MaxNickRunes)
	got := UniqueNick(full, taken(map[string]bool{full: true}))
	if len([]rune(got)) != MaxNickRunes {
		t.Fatalf("suffix at the cap made %d runes, want %d", len([]rune(got)), MaxNickRunes)
	}
	if got != strings.Repeat("ã", MaxNickRunes-1)+"2" {
		t.Fatalf("cap clash produced %q, want 23 runes of base plus 2", got)
	}

	// UniqueNick itself does not consult rooms or databases: it never rewrites
	// spelling, case or accents of a base it kept.
	if got := UniqueNick("João", taken(map[string]bool{"João": true, "João2": false})); got != "João2" {
		t.Fatalf("accented name became %q, want João2", got)
	}
}

// TestEmptyNickMeansAbsentAndClears pins the sanitized-empty rule: sending
// nothing, sending blanks and sending control chars are the SAME state — no
// entry in the map — and re-sending an empty nick clears a name that was set.
func TestEmptyNickMeansAbsentAndClears(t *testing.T) {
	s := newTestTable(t)
	for _, raw := range []string{"", "   ", "\x00\x01", "\t \r\n "} {
		got, err := s.SetNick(1, raw)
		if err != nil {
			t.Fatalf("SetNick(%q): %v", raw, err)
		}
		if got != "" {
			t.Fatalf("SetNick(%q) stored %q, want absent", raw, got)
		}
		if names := s.Names(); names != nil {
			t.Fatalf("names after SetNick(%q) = %v, want no map", raw, names)
		}
		if st := s.StateFor(0); st.Names != nil {
			t.Fatalf("state names after SetNick(%q) = %v, want absent", raw, st.Names)
		}
	}
	if _, err := s.SetNick(1, "Pica-Pau"); err != nil {
		t.Fatalf("SetNick: %v", err)
	}
	if len(s.Names()) != 1 {
		t.Fatalf("names = %v, want the one seat named", s.Names())
	}
	if _, err := s.SetNick(1, "  \x00  "); err != nil {
		t.Fatalf("SetNick clear: %v", err)
	}
	if names := s.Names(); names != nil {
		t.Fatalf("names after clearing = %v, want no map", names)
	}
}

// TestObserverReceivesSameNamesMap pins that a watcher — never a seat, never in
// the hub roster — gets the very same map the players get, and that it keeps up
// when a name changes: the session's roster re-push fans out to observers.
func TestObserverReceivesSameNamesMap(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	sock := newSockets(t, 3)

	first, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	drain(t, sock.clients[0], 3) // seat_assigned + seat_state + room (nameless)

	s.AddObserver(sock.serverConns[2])
	if s.Observers() != 1 {
		t.Fatalf("observers = %d, want 1", s.Observers())
	}
	if _, err := s.SetNick(first.Index, "Nazar\u00e9"); err != nil {
		t.Fatalf("SetNick: %v", err)
	}

	names, raw := namedFrame(t, sock.clients[2], protocol.TRoom)
	if len(names) != 1 || names[seatKey(first.Index)] != "Nazar\u00e9" {
		t.Fatalf("observer room names = %v, want seat %d named: %s", names, first.Index, raw)
	}
	// The player seat gets the very same map from the very same broadcast.
	if playerNames, raw := namedFrame(t, sock.clients[0], protocol.TRoom); len(playerNames) != 1 ||
		playerNames[seatKey(first.Index)] != "Nazar\u00e9" {
		t.Fatalf("player room names = %v, want seat %d named: %s", playerNames, first.Index, raw)
	}
	// A second name lands on both sockets too.
	if _, err := s.SetNick((first.Index+1)%Seats, "Nazar\u00e9"); err != nil {
		t.Fatalf("SetNick second: %v", err)
	}
	observerNames, raw := namedFrame(t, sock.clients[2], protocol.TRoom)
	playerNames, raw2 := namedFrame(t, sock.clients[0], protocol.TRoom)
	if len(observerNames) != 2 || len(playerNames) != 2 {
		t.Fatalf("observer sees %v, player sees %v, want the same two-seat map (%s / %s)",
			observerNames, playerNames, raw, raw2)
	}
	for seat, want := range map[string]string{seatKey(first.Index): "Nazar\u00e9", seatKey((first.Index + 1) % Seats): "Nazar\u00e9"} {
		if observerNames[seat] != want || playerNames[seat] != want {
			t.Fatalf("seat %q: observer %q, player %q, want %q", seat, observerNames[seat], playerNames[seat], want)
		}
	}
	// An observer is not a seat: it never appears among the map's keys, and it
	// is not in the roster the map rides on.
	if _, ok := observerNames[seatKey(3)]; ok && room.SeatState(3) != protocol.SeatConnected {
		t.Fatalf("observer got a seat entry in the names map: %v", observerNames)
	}
	var roster struct {
		Seats []protocol.SeatInfo `json:"seats"`
	}
	if err := json.Unmarshal([]byte(raw), &roster); err != nil {
		t.Fatalf("decode roster seats: %v (%s)", err, raw)
	}
	if len(roster.Seats) != Seats {
		t.Fatalf("roster carries %d seats, want the table's %d (never the watcher)", len(roster.Seats), Seats)
	}
	for _, si := range roster.Seats {
		if si.Conn == protocol.ConnHuman && observerNames[seatKey(si.I)] == "" {
			t.Fatalf("human seat %d is in the roster but has no name although it sent one", si.I)
		}
	}
}

// TestNickWireShapeIsAdditive pins the §1 additive law on the wire: `nick` is
// optional on create/join (a v0 payload still decodes, and a v0-shaped payload
// emits no key), and `names` is optional on room/state.
func TestNickWireShapeIsAdditive(t *testing.T) {
	v0Create := []byte(`{"v":0,"t":"create","game":"king"}`)
	v0Join := []byte(`{"v":0,"t":"join","code":"KITCHEN-42"}`)
	for _, raw := range [][]byte{v0Create, v0Join} {
		msg, err := protocol.Decode(raw)
		if err != nil {
			t.Fatalf("a v0 peer's %s is refused: %v", raw, err)
		}
		switch m := msg.(type) {
		case *protocol.Create:
			if m.Nick != "" || m.Game != "king" {
				t.Fatalf("v0 create decoded as %+v", m)
			}
		case *protocol.Join:
			if m.Nick != "" || m.Code != "KITCHEN-42" {
				t.Fatalf("v0 join decoded as %+v", m)
			}
		default:
			t.Fatalf("decoded %T, want create/join", msg)
		}
	}

	withNick, err := protocol.Encode(protocol.Join{
		Envelope: protocol.Envelope{V: protocol.Version, T: protocol.TJoin},
		Code:     "KITCHEN-42",
		Nick:     "Sardinha",
	})
	if err != nil {
		t.Fatalf("Encode join: %v", err)
	}
	if !strings.Contains(string(withNick), `"nick":"Sardinha"`) {
		t.Fatalf("join with nick encodes as %s", withNick)
	}
	without, err := protocol.Encode(protocol.Create{
		Envelope: protocol.Envelope{V: protocol.Version, T: protocol.TCreate},
		Game:     "king",
	})
	if err != nil {
		t.Fatalf("Encode create: %v", err)
	}
	if strings.Contains(string(without), "nick") {
		t.Fatalf("a v0 create gained a key: %s", without)
	}
	nameless, err := protocol.Encode(protocol.Room{Code: "KITCHEN-42", Game: "king"})
	if err != nil {
		t.Fatalf("Encode room: %v", err)
	}
	if strings.Contains(string(nameless), "names") {
		t.Fatalf("a nameless room gained a key: %s", nameless)
	}
	if protocol.VersionMinor != 7 || protocol.VersionName != "v0.7" || protocol.Version != 0 {
		t.Fatalf("protocol version = %s (%d.%d), want v0.7 (0.7)",
			protocol.VersionName, protocol.Version, protocol.VersionMinor)
	}
}

// TestNickOffTableSeatIsRefused pins that a nick cannot address a seat that is
// not on the table: no entry, no panic, and the map stays absent.
func TestNickOffTableSeatIsRefused(t *testing.T) {
	s := newTestTable(t)
	for _, seat := range []int{-1, Seats, Seats + 7} {
		if _, err := s.SetNick(seat, "Ghost"); err == nil {
			t.Fatalf("SetNick(%d) was accepted, want an illegal-seat error", seat)
		}
		if s.Nick(seat) != "" {
			t.Fatalf("Nick(%d) = %q, want empty", seat, s.Nick(seat))
		}
	}
	if names := s.Names(); names != nil {
		t.Fatalf("names = %v, want no map", names)
	}
}

// namesOf decodes the `names` map of one frame that was already read, so a test
// can assert on the payload of a SPECIFIC frame (order pins) instead of the
// first frame of a type.  nil means the key was absent from that payload.
func namesOf(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	var payload struct {
		Names map[string]string `json:"names"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode names of %s: %v", raw, err)
	}
	return payload.Names
}

// namesInFrame reads frames until one of the wanted type arrives and decodes
// its `names` map, reporting whether the key was present at all.  Skipping the
// frames before it is deliberate: these pins are about the payload of ONE
// message type, and the hub's own seat/roster frames come first.
func namesInFrame(t *testing.T, c *ws.Client, want string) (map[string]string, string, bool) {
	t.Helper()
	for i := 0; i < 16; i++ {
		raw, env := nextFrame(t, c)
		if env.T != want {
			continue
		}
		var payload struct {
			Names map[string]string `json:"names"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatalf("decode %s names (%v): %s", want, err, raw)
		}
		return payload.Names, string(raw), payload.Names != nil
	}
	t.Fatalf("no %s frame within 16 frames", want)
	return nil, "", false
}

// namedFrame is namesInFrame for the case where the map MUST be there.
func namedFrame(t *testing.T, c *ws.Client, want string) (map[string]string, string) {
	t.Helper()
	names, raw, ok := namesInFrame(t, c, want)
	if !ok {
		t.Fatalf("%s frame carries no `names` map: %s", want, raw)
	}
	return names, raw
}

// seatKey renders a seat index the way the §4 `names` map keys it.
func seatKey(seat int) string {
	return strconv.Itoa(seat)
}

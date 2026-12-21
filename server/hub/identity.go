package hub

import "cardmaster-local/server/protocol"

// assignment is called with Room.mu held. Attribution is only sent to the
// owning socket and remains unchanged on resume, including after HTTP logout.
func (s *Seat) assignment() protocol.SeatAssigned {
	message := protocol.SeatAssigned{Seat: s.Index, Token: s.Token}
	if s.identitySet {
		anonymous := s.identity.Anonymous
		message.Anonymous = &anonymous
		message.AccountID = s.identity.RankingAccount()
	}
	return message
}

// SeatIdentity snapshots the immutable attribution of this seat occupation.
func (r *Room) SeatIdentity(index int) Identity {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index < 0 || index >= len(r.seats) {
		return Identity{Anonymous: true}
	}
	return r.seats[index].identity
}

// TransitionIdentity replaces an owned waiting-room occupation and rotates its
// resume credential. Caller holds the lobby and connection ownership fences.
func (r *Room) TransitionIdentity(seat *Seat, identity Identity, nick string) (protocol.SeatAssigned, error) {
	token, err := newToken()
	if err != nil {
		return protocol.SeatAssigned{}, err
	}
	r.mu.Lock()
	if !r.waiting || r.started || r.resolveLocked(seat) != seat || seat.State != SeatConnected || seat.Conn == nil {
		r.mu.Unlock()
		return protocol.SeatAssigned{}, lobbyError(protocol.ErrCodePhasePlaying)
	}
	identity = identity.forTransition()
	seat.identity = identity
	seat.identitySet = true
	seat.identityTransitioned = true
	seat.Registered = !identity.Anonymous
	seat.Token = token
	assignment := seat.assignment()
	assignment.Nick = nick
	r.mu.Unlock()
	return assignment, nil
}

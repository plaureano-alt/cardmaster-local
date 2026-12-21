
package hub

import "cardmaster-local/server/protocol"

type roomOnlineFields struct{}

func (r *Room) populateOnlineRosterLocked(s *Seat, row *protocol.SeatInfo, key string) {
	if s.occupied() {
		row.Anonymous = true
	}
}

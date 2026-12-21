package hub

// Interruptions returns monotonically increasing transport/leave witnesses.
// They are updated under the transition lock, before deferred event delivery.
func (r *Room) Interruptions() [4]uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.interruptionsLocked()
}

// interruptionsLocked copies the journal carried by the room's fixed seats.
// The caller must hold r.mu, including while checkpointing the room.
func (r *Room) interruptionsLocked() [4]uint64 {
	var counts [4]uint64
	for i, s := range r.seats {
		counts[i] = s.interruptions
	}
	return counts
}

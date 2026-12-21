package hub

import (
	"errors"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
)

// TestRosterPublicationKeepsStateUnlocked checks lock order without time-based
// scheduling assumptions: the channels order entry, mutation and release.
func TestRosterPublicationKeepsStateUnlocked(t *testing.T) {
	h := NewHub()
	r, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(r.Code) })
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	defer close(release)
	go func() {
		done <- r.PublishRoom(func(info protocol.Room) error {
			close(entered)
			<-release
			return nil
		})
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("publication did not enter")
	}
	if r.rosterMu.TryLock() {
		r.rosterMu.Unlock()
		t.Fatal("publication did not serialize delivery")
	}
	mutated := make(chan error, 1)
	go func() { mutated <- r.ConfigureLobby(4, "Changed while sending", true, 0) }()
	select {
	case err := <-mutated:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("socket delivery held the room-state lock")
	}
	// Let the first callback finish, then require a fresh, complete capture.
	release <- struct{}{}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := r.PublishRoom(func(info protocol.Room) error {
		if !info.Private || info.Name != "Changed while sending" || len(info.Seats) != 4 {
			t.Errorf("stale publication: %+v", info)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestRosterPublicationUnlocksAfterDeliveryError(t *testing.T) {
	r, err := NewHub().Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("closed socket")
	if err := r.PublishRoom(func(protocol.Room) error { return want }); !errors.Is(err, want) {
		t.Fatalf("delivery error = %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- r.PublishRoom(func(protocol.Room) error { return nil }) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("failed delivery leaked publication lock")
	}
}

type rosterListener struct{ rooms []protocol.Room }

func (l *rosterListener) OnRoomEvent(_ string, event string, payload any) {
	if event == protocol.TRoom {
		l.rooms = append(l.rooms, payload.(protocol.Room))
	}
}

func TestRosterPublicationRefreshesDelayedLifecycleEffect(t *testing.T) {
	listener := &rosterListener{}
	r, err := NewHub(NewListener(listener)).Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	// Capture an effect before the current metadata/seat vector exists. This
	// is exactly what a lifecycle transition does before dropping r.mu.
	r.mu.Lock()
	old := r.roomEffect()
	r.mu.Unlock()
	if err := r.ConfigureLobby(4, "Latest roster", true, 0); err != nil {
		t.Fatal(err)
	}
	r.apply([]effect{old})
	if len(listener.rooms) != 1 {
		t.Fatalf("dropped/duplicate lifecycle event: %+v", listener.rooms)
	}
	got := listener.rooms[0]
	if !got.Private || got.Name != "Latest roster" || len(got.Seats) != 4 {
		t.Fatalf("published captured effect instead of current roster: %+v", got)
	}
}

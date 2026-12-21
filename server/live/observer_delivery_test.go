package live

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

// stalledWatcher deliberately ignores network deadlines. Removal must isolate
// even an in-flight adapter write; the test releases it only during cleanup.
type stalledWatcher struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (w *stalledWatcher) WriteText([]byte) error {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return nil
}

type rosterWatcher struct {
	mu    sync.Mutex
	rooms []protocol.Room
}

func (w *rosterWatcher) WriteText(raw []byte) error {
	var info protocol.Room
	if err := json.Unmarshal(raw, &info); err != nil {
		return err
	}
	if info.T == protocol.TRoom {
		w.mu.Lock()
		w.rooms = append(w.rooms, info)
		w.mu.Unlock()
	}
	return nil
}

// closedStalledWatcher reports retirement without cooperating with WriteText.
// The guard waits for a policy action, not for an assumed scheduling delay.
type closedStalledWatcher struct {
	stalledWatcher
	closed    chan struct{}
	closeOnce sync.Once
}

func (w *closedStalledWatcher) Close() error {
	w.closeOnce.Do(func() { close(w.closed) })
	// Even a non-cooperative adapter's teardown cannot retain publication.
	<-w.release
	return nil
}

func TestStalledObserverIsClosedWithoutDroppingHealthyEvents(t *testing.T) {
	h := hub.NewHub()
	r, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(r.Code) })
	s := New(r)
	slow := &closedStalledWatcher{stalledWatcher: stalledWatcher{entered: make(chan struct{}), release: make(chan struct{})}, closed: make(chan struct{})}
	defer close(slow.release)
	healthy := &rosterWatcher{}
	s.AddObserver(slow)
	s.AddObserver(healthy)
	done := make(chan error, 1)
	go func() { done <- s.SendRoom() }()
	select {
	case <-slow.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("writer did not enter")
	}
	select {
	case <-slow.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("stalled subscription was not explicitly closed")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stalled observer retained publication after retirement")
	}
	if s.Observers() != 1 {
		t.Fatalf("observer count = %d", s.Observers())
	}
	if err := r.ConfigureLobby(4, "After timeout", true, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SendRoom(); err != nil {
		t.Fatal(err)
	}
	healthy.mu.Lock()
	defer healthy.mu.Unlock()
	if len(healthy.rooms) != 2 || !healthy.rooms[1].Private || healthy.rooms[1].Name != "After timeout" {
		t.Fatalf("healthy watcher lost roster events: %+v", healthy.rooms)
	}
}

// Match cardmasterd's hub listener: live's own listener forwards seat events,
// while the transport forwards lifecycle room events with session names.
type observerRosterForwarder struct{ session *Session }

func (f *observerRosterForwarder) OnRoomEvent(_ string, kind string, payload any) {
	if kind == protocol.TRoom {
		f.session.ForwardRoomToObservers(payload.(protocol.Room))
	}
}

func TestFailedSeatedWriteStillReachesObserver(t *testing.T) {
	h := hub.NewHub()
	r, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(r.Code) })
	s := New(r)
	sock := newSockets(t, 1)
	if _, _, err := r.Join(4, sock.serverConns[0]); err != nil {
		t.Fatal(err)
	}
	healthy := &rosterWatcher{}
	s.AddObserver(healthy)
	_ = sock.serverConns[0].Close()
	if err := s.SendRoom(); err == nil {
		t.Fatal("closed seated writer succeeded")
	}
	healthy.mu.Lock()
	defer healthy.mu.Unlock()
	if len(healthy.rooms) != 1 {
		t.Fatalf("seated failure dropped observer event: %+v", healthy.rooms)
	}
}

func TestRemovedStalledObserverDoesNotBlockRoster(t *testing.T) {
	for _, private := range []bool{false, true} {
		t.Run(map[bool]string{false: "private_to_public", true: "public_to_private"}[private], func(t *testing.T) {
			forward := &observerRosterForwarder{}
			h := hub.NewHub(hub.NewListener(forward))
			r, err := h.Create(protocol.GameKing)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Delete(r.Code) })
			if err := r.ConfigureLobby(4, "Before", !private, 0); err != nil {
				t.Fatal(err)
			}
			s := New(r)
			forward.session = s
			sock := newSockets(t, 1)
			slow := &stalledWatcher{entered: make(chan struct{}), release: make(chan struct{})}
			defer close(slow.release)
			s.AddObserver(slow)
			first := make(chan error, 1)
			go func() { first <- s.SendRoom() }()
			select {
			case <-slow.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("first roster did not reach stalled observer")
			}
			s.RemoveObserver(slow)
			healthy := &rosterWatcher{}
			s.AddObserver(healthy)
			later := make(chan error, 1)
			go func() {
				// Real hub lifecycle publications, not a test-only lock fence.
				seat, _, err := r.Join(4, sock.serverConns[0])
				if err == nil {
					_, err = s.SetNick(seat.Index, "Ana")
				}
				if err == nil {
					err = r.Rename(seat.Index, "After")
				}
				if err == nil {
					err = r.SetPrivate(seat.Index, private)
				}
				if err == nil {
					err = s.SendRoom()
				}
				later <- err
			}()
			select {
			case err := <-later:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("removed stalled observer blocked join/name/visibility publication")
			}
			select {
			case err := <-first:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("removed observer retained first publication")
			}
			healthy.mu.Lock()
			rooms := append([]protocol.Room(nil), healthy.rooms...)
			healthy.mu.Unlock()
			if len(rooms) != 3 {
				t.Fatalf("lost observer events: %+v", rooms)
			}
			last := rooms[len(rooms)-1]
			if last.Private != private || last.Name != "After" || last.Names["0"] != "Ana" || len(last.Seats) != 4 || last.Seats[0].Conn != protocol.ConnHuman {
				t.Fatalf("stale final roster: %+v", last)
			}
			left := make(chan error, 1)
			go func() { left <- r.LeaveSeat(0) }()
			select {
			case err := <-left:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("removed stalled writer blocked leave")
			}
			healthy.mu.Lock()
			defer healthy.mu.Unlock()
			if len(healthy.rooms) != 4 || healthy.rooms[3].Seats[0].Conn != protocol.ConnGone || healthy.rooms[3].Private != private {
				t.Fatalf("lost leave publication: %+v", healthy.rooms)
			}
		})
	}
}

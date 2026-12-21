package live

import (
	"sync"
	"time"
)

// observerWriteTimeout is a failure budget, not an event-dropping queue. A
// watcher that cannot accept a frame in this time is unsubscribed and closed;
// it must reconnect for a fresh snapshot. Healthy watchers receive every event.
const observerWriteTimeout = 2 * time.Second

// observerDelivery serializes writes to one subscription. Removal cancels the
// wait even if an adapter's WriteText ignores Close. Production ws.Conn also
// bounds the underlying write, so cancellation leaves no stuck network worker.
type observerDelivery struct {
	conn ObserverSocket
	mu   sync.Mutex
	done chan struct{}
	once sync.Once
	// lastState is guarded by the owning session's fanMu.
	lastState []byte
}

func (o *observerDelivery) stop() { o.once.Do(func() { close(o.done) }) }

// closeSocket must not wait for the delivery mutex: ws.Close interrupts a write
// before taking its own write lock. Test adapters may omit Close; at most their
// one in-flight call survives removal (the adapter owns unblocking that call).
func (o *observerDelivery) closeSocket() {
	if conn, ok := o.conn.(interface{ Close() error }); ok {
		_ = conn.Close()
	}
}

// writeObserver keeps the synchronous fanout contract (including handler wire
// fences) while making subscription removal and transport failure cancellable.
// No subscription-list lock is held during a write or while awaiting it.
func (s *Session) writeObserver(o *observerDelivery, raw []byte) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	select {
	case <-o.done:
		return false
	default:
	}
	result := make(chan error, 1)
	go func() { result <- o.conn.WriteText(raw) }()
	timer := time.NewTimer(observerWriteTimeout)
	defer timer.Stop()
	select {
	case err := <-result:
		if err == nil {
			return true
		}
	case <-o.done:
	case <-timer.C:
	}
	// Retire exactly this subscription, not a replacement on the same handle.
	s.removeObserver(o)
	// Socket teardown is isolated too: an adapter's Close must not extend
	// room publication. ws.Conn.Close interrupts its in-flight write.
	go o.closeSocket()
	return false
}

func (s *Session) removeObserver(target *observerDelivery) {
	s.omu.Lock()
	defer s.omu.Unlock()
	target.stop()
	for i, other := range s.watchers {
		if other == target {
			s.watchers = append(s.watchers[:i], s.watchers[i+1:]...)
			return
		}
	}
}

package androidbind

import (
	"testing"

	"cardmaster-local/localengine"
)

func TestStartStopPortAndLANURLsJSON(t *testing.T) {
	original := startLocal
	startLocal = func(cfg localengine.Config) (*localengine.Server, error) {
		cfg.UpstreamOrigin = "http://127.0.0.1:1"
		cfg.UpstreamWS = "ws://127.0.0.1:1/ws"
		return localengine.Start(cfg)
	}
	t.Cleanup(func() { startLocal = original })
	port, err := Start(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Stop() })
	if port <= 0 || Port() != port {
		t.Fatalf("port = %d, current = %d", port, Port())
	}
	if got := LANURLsJSON(); got != "[]" {
		t.Fatalf("LAN URLs = %s", got)
	}
	if InstanceID() == "" || ActiveRooms() != 0 {
		t.Fatalf("instance = %q, rooms = %d", InstanceID(), ActiveRooms())
	}
	if _, err := Start(t.TempDir(), true); err == nil {
		t.Fatal("starting twice succeeded")
	}
	if err := Stop(); err != nil {
		t.Fatal(err)
	}
	if Port() != 0 || InstanceID() != "" || ActiveRooms() != 0 {
		t.Fatal("server remains visible after stopping")
	}
}

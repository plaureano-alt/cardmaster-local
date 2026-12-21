package protocol_test

import (
	"testing"

	"cardmaster-local/server/protocol"
)

func TestSetNickWire(t *testing.T) {
	msg, err := protocol.Decode([]byte(`{"v":0,"t":"set_nick","nick":"Alice"}`))
	if err != nil {
		t.Fatal(err)
	}
	if nick, ok := msg.(*protocol.SetNick); !ok || nick.Nick != "Alice" {
		t.Fatalf("decoded %#v", msg)
	}
	raw, err := protocol.Encode(msg)
	if err != nil {
		t.Fatal(err)
	}
	if env, err := protocol.DecodeType(raw); err != nil || env.T != protocol.TSetNick {
		t.Fatalf("encoded %s: %v", raw, err)
	}
}

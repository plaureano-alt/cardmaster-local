
package protocol

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestLocalTableMessagesExcludeOnlineAssignment(t *testing.T) {
	field := "Dupli" + "cate"
	for _, value := range []any{RoomCreate{}, BridgeInfo{}} {
		if _, ok := reflect.TypeOf(value).FieldByName(field); ok {
			t.Errorf("%T exposes an online assignment", value)
		}
	}
}

func TestLocalLobbyEnvelopeRoundTrip(t *testing.T) {
	raw, err := Encode(RoomCreate{Game: GameKing, Nick: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	env, err := DecodeType(raw)
	if err != nil || env != (Envelope{V: 0, T: TRoomCreate}) {
		t.Fatalf("envelope = %+v, %v", env, err)
	}
	message, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := message.(*RoomCreate)
	if !ok || got.Game != GameKing || got.Nick != "Ada" {
		t.Fatalf("decoded message = %#v", message)
	}
}

func TestLocalRejectsUnknownMessage(t *testing.T) {
	_, err := Decode([]byte(`{"v":0,"t":"unknown_future_msg"}`))
	if !errors.Is(err, ErrUnknownType) {
		t.Fatalf("unknown message: got %v, want unknown type", err)
	}
}

func TestLocalRejectsUnknownLobbyCommands(t *testing.T) {
	for _, name := range []string{"future_lobby_cmd", "future_lobby_event", "future_lobby_join"} {
		t.Run(name, func(t *testing.T) {
			_, err := Decode([]byte(fmt.Sprintf(`{"v":0,"t":%q}`, name)))
			if !errors.Is(err, ErrUnknownType) {
				t.Fatalf("Decode(%q): got %v, want unknown type", name, err)
			}
		})
	}
}

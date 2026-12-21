
package hub

import (
	"reflect"
	"testing"
)

func TestLocalIdentityHasNoOnlineAttribution(t *testing.T) {
	typ := reflect.TypeOf(Identity{})
	for _, name := range []string{"AccountID", "BotID", "API"} {
		if _, ok := typ.FieldByName(name); ok {
			t.Errorf("local Identity exposes online field %s", name)
		}
	}
	if got := (Identity{Anonymous: true}).RankingAccount(); got != "" {
		t.Errorf("anonymous local identity ranking account = %q", got)
	}
}

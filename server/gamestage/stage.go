// Package gamestage owns the development-stage policy for each game.
package gamestage

import (
	_ "embed"
	"encoding/json"
)

// registryJSON is also read by the Node picker-mirror pin. Change a game's
// maturity here, never at a room or directory call site.
//
//go:embed stages.json
var registryJSON []byte

var registry = func() map[string]string {
	var stages map[string]string
	if err := json.Unmarshal(registryJSON, &stages); err != nil {
		panic(err)
	}
	return stages
}()

// ForGame returns a locale-neutral stage code, or empty for an unknown game.
// Empty stages are omitted on the wire; unknown games never inherit maturity.
func ForGame(game string) string {
	return registry[game]
}

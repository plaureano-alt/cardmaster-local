package live

import (
	"encoding/json"
	"testing"
)

// Snapshot and resume share stateForLocked; the public decision is additive.
func TestBeneficiadoChoiceSnapshot262(t *testing.T) {
	s := silentPrice(t, "2+")
	for _, choice := range []string{"", "accept", "cartear", "nulos", "frustrado"} {
		s.table.BeneficiadoChoice = choice
		for seat := 0; seat < Seats; seat++ {
			state := s.stateForLocked(seat)
			if state.BeneficiadoChoice != choice {
				t.Fatalf("seat %d choice = %q, want %q", seat, state.BeneficiadoChoice, choice)
			}
			data, err := json.Marshal(state)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(data, &wire); err != nil {
				t.Fatal(err)
			}
			got, present := wire["beneficiado_choice"]
			if (choice != "") != present || present && got != choice {
				t.Fatalf("choice %q: wire = %s", choice, data)
			}
		}
	}
}

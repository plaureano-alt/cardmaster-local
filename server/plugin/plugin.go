// GamePlugin: the cross-language contract every game implementation exposes.
//
// A plugin replays a scenario fixture (see scenario.go and
// `conformance/schema.md`) step by step and reports, per step, whether the
// implementation agrees with the fixture's expectation.  The interface is
// game-agnostic: seat counts vary, steps carry opaque JSON payloads and the
// step kinds are exactly the six of schema_version 0.
//
// Implementations must be deterministic: the same fixture always produces the
// same verdicts, winners and scores.
package plugin

import "fmt"

// GamePlugin replays scenario fixtures of one game family.
type GamePlugin interface {
	// Game is the family name this plugin owns (e.g. "king"); it must match
	// the envelope's `game` field.
	Game() string

	// Replay walks the scenario's steps in order and returns the first
	// divergence from the fixture's expectations, or nil when the fixture
	// replays cleanly (all verdicts, winners and scores agree).
	Replay(scenario *Scenario) error
}

// VerdictError reports where a replay diverged: scenario id, step index,
// step kind and expected vs. actual values (schema.md, replay algorithm 4).
type VerdictError struct {
	ScenarioID string
	StepIndex  int
	Kind       StepKind
	Expected   string
	Actual     string
	Reason     string
}

// Error renders the divergence in the shape the corpus gate reports.
func (e *VerdictError) Error() string {
	return fmt.Sprintf("%s: step %d (%s): %s: expected=%s actual=%s",
		e.ScenarioID, e.StepIndex, e.Kind, e.Reason, e.Expected, e.Actual)
}

// NewVerdictError builds a divergence report for one step.  scenario may be
// nil: the replay walk adds the scenario id and step index when it wraps it.
func NewVerdictError(scenario *Scenario, index int, kind StepKind, reason, expected, actual string) *VerdictError {
	id := ""
	if scenario != nil {
		id = scenario.ScenarioID
		if id == "" {
			id = scenario.Source
		}
	}
	return &VerdictError{
		ScenarioID: id,
		StepIndex:  index,
		Kind:       kind,
		Expected:   expected,
		Actual:     actual,
		Reason:     reason,
	}
}

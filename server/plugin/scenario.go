// Scenario fixtures: the cross-language contract of the platform.
//
// A corpus file is a *scenario*: a deterministic script of steps that every
// implementation of a game must replay identically.  This file is the Go side
// of `conformance/schema.md` (schema_version 0): the envelope, the generic
// step vocabulary and the structural validation the replay algorithm demands.
//
// Step payloads are deliberately opaque (json.RawMessage): their contents are
// owned by the game plugin, so the reader never assumes King fields.
package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SchemaVersion is the fixture format version this reader understands.
const SchemaVersion = 0

// StepKind is one of the step flavours defined by schema.md.
type StepKind string

// The step kinds understood by schema_version 0.  Unknown kinds are rejected.
const (
	KindSetup             StepKind = "setup"
	KindPlay              StepKind = "play"
	KindAssertLegal       StepKind = "assert_legal"
	KindAssertIllegal     StepKind = "assert_illegal"
	KindExpectTrickWinner StepKind = "expect_trick_winner"
	KindExpectScores      StepKind = "expect_scores"
)

// The live-auction kinds of schema.md's amendment 2026-11-12.  They are
// additive to schema_version 0: a reader that does not implement them must
// reject them loudly, never skip them.
const (
	KindBid                 StepKind = "bid"
	KindBidPass             StepKind = "bid_pass"
	KindAuctionCurto        StepKind = "auction_curto"
	KindAssertLegalBid      StepKind = "assert_legal_bid"
	KindAssertIllegalBid    StepKind = "assert_illegal_bid"
	KindExpectAuctionClosed StepKind = "expect_auction_closed"
	KindSetTrump            StepKind = "set_trump"
)

// AuctionKinds is the closed vocabulary added by the auction amendment.
var AuctionKinds = []StepKind{
	KindBid, KindBidPass, KindAuctionCurto, KindAssertLegalBid, KindAssertIllegalBid,
	KindExpectAuctionClosed, KindSetTrump,
}

// knownKinds is the closed vocabulary of schema_version 0 (amendment included).
var knownKinds = map[StepKind]bool{
	KindSetup:               true,
	KindPlay:                true,
	KindAssertLegal:         true,
	KindAssertIllegal:       true,
	KindExpectTrickWinner:   true,
	KindExpectScores:        true,
	KindBid:                 true,
	KindBidPass:             true,
	KindAuctionCurto:        true,
	KindAssertLegalBid:      true,
	KindAssertIllegalBid:    true,
	KindExpectAuctionClosed: true,
	KindSetTrump:            true,
}

// scenarioIDPattern is the fixture-name grammar from schema.md.
var scenarioIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Scenario is one parsed corpus fixture.
type Scenario struct {
	SchemaVersion int
	Game          string
	ScenarioID    string
	Description   string
	Tags          []string
	Seed          *int64
	Steps         []Step
	Source        string
}

// Step is one scripted step: kind + seat + opaque payload/expectation.
//
// Every raw field is kept in Fields so a plugin can read its own optional
// keys (e.g. King's `legal_cards`) without the reader knowing them.
type Step struct {
	Kind   StepKind
	Note   string
	Fields map[string]json.RawMessage
}

// UnmarshalJSON parses one step and enforces its per-kind required fields.
func (s *Step) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("step tem de ser um objeto JSON: %w", err)
	}
	kindRaw, ok := fields["kind"]
	if !ok {
		return errors.New("step sem 'kind'")
	}
	var kind string
	if err := json.Unmarshal(kindRaw, &kind); err != nil {
		return fmt.Errorf("step 'kind' tem de ser uma string: %w", err)
	}
	if !knownKinds[StepKind(kind)] {
		return fmt.Errorf("kind desconhecido: %q", kind)
	}
	if raw, ok := fields["note"]; ok {
		var note string
		if err := json.Unmarshal(raw, &note); err != nil {
			return fmt.Errorf("step 'note' tem de ser uma string: %w", err)
		}
		s.Note = note
	}
	if err := checkStepShape(StepKind(kind), fields); err != nil {
		return err
	}
	s.Kind = StepKind(kind)
	s.Fields = fields
	return nil
}

// checkStepShape enforces the required/optional columns of the step table.
func checkStepShape(kind StepKind, fields map[string]json.RawMessage) error {
	if kindNeedsPayload(kind) {
		raw, ok := fields["payload"]
		if !ok {
			return fmt.Errorf("step %s precisa de 'payload'", kind)
		}
		if !isJSONObject(raw) {
			return fmt.Errorf("step %s: payload tem de ser um objeto", kind)
		}
	}
	if kindNeedsSeat(kind) {
		raw, ok := fields["seat"]
		if !ok {
			return fmt.Errorf("step %s precisa de 'seat'", kind)
		}
		if _, err := decodeInt(raw); err != nil {
			return fmt.Errorf("step %s: seat tem de ser um inteiro: %w", kind, err)
		}
	}
	if kindNeedsExpected(kind) {
		if _, ok := fields["expected"]; !ok {
			return fmt.Errorf("step %s precisa de 'expected'", kind)
		}
	}
	return nil
}

func kindNeedsPayload(kind StepKind) bool {
	switch kind {
	case KindSetup, KindPlay, KindAssertLegal, KindAssertIllegal,
		KindBid, KindAssertLegalBid, KindAssertIllegalBid, KindSetTrump:
		return true
	}
	return false
}

func kindNeedsSeat(kind StepKind) bool {
	switch kind {
	case KindPlay, KindAssertLegal, KindAssertIllegal,
		KindBid, KindBidPass, KindAuctionCurto, KindAssertLegalBid, KindAssertIllegalBid, KindSetTrump:
		return true
	}
	return false
}

func kindNeedsExpected(kind StepKind) bool {
	switch kind {
	case KindExpectTrickWinner, KindExpectScores, KindExpectAuctionClosed:
		return true
	}
	return false
}

// Field returns a raw step field (payload keys live inside Payload()).
func (s *Step) Field(name string) (json.RawMessage, bool) {
	raw, ok := s.Fields[name]
	return raw, ok
}

// Payload returns the step's opaque action/setup payload.
func (s *Step) Payload() (json.RawMessage, error) {
	raw, ok := s.Field("payload")
	if !ok {
		return nil, fmt.Errorf("step %s sem payload", s.Kind)
	}
	return raw, nil
}

// Expected returns the step's opaque expectation value.
func (s *Step) Expected() (json.RawMessage, error) {
	raw, ok := s.Field("expected")
	if !ok {
		return nil, fmt.Errorf("step %s sem expected", s.Kind)
	}
	return raw, nil
}

// Seat returns the actor seat of a verdict/mutation step (0-based).
func (s *Step) Seat() (int, error) {
	raw, ok := s.Field("seat")
	if !ok {
		return 0, fmt.Errorf("step %s sem seat", s.Kind)
	}
	return decodeInt(raw)
}

// ExpectedInt decodes an `expected` scalar (e.g. a trick winner seat).
func (s *Step) ExpectedInt() (int, error) {
	raw, err := s.Expected()
	if err != nil {
		return 0, err
	}
	return decodeInt(raw)
}

// ExpectedInts decodes an `expected` list (e.g. the score vector).
func (s *Step) ExpectedInts() ([]int, error) {
	raw, err := s.Expected()
	if err != nil {
		return nil, err
	}
	var out []int
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("expected tem de ser uma lista de inteiros: %w", err)
	}
	return out, nil
}

// scenarioWire mirrors the envelope with pointers for the optional fields.
type scenarioWire struct {
	SchemaVersion *int      `json:"schema_version"`
	Game          *string   `json:"game"`
	ScenarioID    *string   `json:"scenario_id"`
	Description   *string   `json:"description"`
	Tags          *[]string `json:"tags"`
	Seed          *int64    `json:"seed"`
	Steps         *[]Step   `json:"steps"`
}

// ParseScenario validates one fixture document (source names the file).
func ParseScenario(data []byte, source string) (*Scenario, error) {
	var wire scenarioWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, fmt.Errorf("%s: cenário tem de ser um objeto JSON: %w", source, err)
	}
	for name, present := range map[string]bool{
		"schema_version": wire.SchemaVersion != nil,
		"game":           wire.Game != nil,
		"scenario_id":    wire.ScenarioID != nil,
		"description":    wire.Description != nil,
		"steps":          wire.Steps != nil,
	} {
		if !present {
			return nil, fmt.Errorf("%s: campo obrigatório em falta: %s", source, name)
		}
	}
	if *wire.SchemaVersion != SchemaVersion {
		return nil, fmt.Errorf("%s: schema_version incompatível: %d (esperado %d)",
			source, *wire.SchemaVersion, SchemaVersion)
	}
	id := *wire.ScenarioID
	if !scenarioIDPattern.MatchString(id) {
		return nil, fmt.Errorf("%s: scenario_id inválido: %q (esperado [a-z0-9][a-z0-9_-]*)", source, id)
	}
	steps := *wire.Steps
	if len(steps) == 0 {
		return nil, fmt.Errorf("%s: steps tem de ser uma lista não vazia", source)
	}
	if err := checkSetupPlacement(steps, source); err != nil {
		return nil, err
	}
	if err := checkAuctionShape(steps, source); err != nil {
		return nil, err
	}
	scenario := &Scenario{
		SchemaVersion: *wire.SchemaVersion,
		Game:          *wire.Game,
		ScenarioID:    id,
		Description:   *wire.Description,
		Steps:         steps,
		Source:        source,
	}
	if wire.Tags != nil {
		scenario.Tags = *wire.Tags
	}
	scenario.Seed = wire.Seed
	return scenario, nil
}

// checkSetupPlacement: setup is optional, but when present it is step 0 once.
func checkSetupPlacement(steps []Step, source string) error {
	indexes := []int{}
	for i := range steps {
		if steps[i].Kind == KindSetup {
			indexes = append(indexes, i)
		}
	}
	if len(indexes) > 1 {
		return fmt.Errorf("%s: só é permitido um step 'setup' (v0)", source)
	}
	if len(indexes) == 1 && indexes[0] != 0 {
		return fmt.Errorf("%s: 'setup' tem de ser o primeiro step (está no índice %d)", source, indexes[0])
	}
	return nil
}

// checkAuctionShape enforces the auction amendment of schema.md: a setup
// carries exactly one of `contract` / `auction`, bid steps are forbidden in a
// fixed-contract scenario, the auction closes exactly once and `set_trump`
// happens exactly once, after the close and before the first `play`.
func checkAuctionShape(steps []Step, source string) error {
	payload := map[string]json.RawMessage{}
	if len(steps) > 0 && steps[0].Kind == KindSetup {
		if raw, ok := steps[0].Field("payload"); ok {
			if err := json.Unmarshal(raw, &payload); err != nil {
				return fmt.Errorf("%s: setup.payload tem de ser um objeto: %w", source, err)
			}
		}
	}
	auction, hasAuction := payload["auction"]
	if hasAuction {
		if _, hasContract := payload["contract"]; hasContract {
			return fmt.Errorf("%s: setup não pode declarar 'contract' e 'auction'", source)
		}
		var shape struct {
			// Wire/persistence key `dono` is frozen for compatibility; pt-PT name: beneficiado.
			Beneficiado *int `json:"dono"`
		}
		if err := json.Unmarshal(auction, &shape); err != nil || shape.Beneficiado == nil {
			return fmt.Errorf("%s: setup.payload.auction precisa de 'dono' (inteiro)", source)
		}
	}
	kinds := make([]StepKind, 0, len(steps))
	for _, step := range steps {
		kinds = append(kinds, step.Kind)
	}
	var auctionSteps []StepKind
	for _, kind := range kinds {
		if kind != KindSetup && isAuctionKind(kind) {
			auctionSteps = append(auctionSteps, kind)
		}
	}
	if !hasAuction {
		if len(auctionSteps) > 0 {
			return fmt.Errorf("%s: lances proibidos num cenário de contrato fixo: %v", source, auctionSteps)
		}
		return nil
	}
	closes := indexesOfKind(kinds, KindExpectAuctionClosed)
	if len(closes) != 1 {
		return fmt.Errorf("%s: o leilão tem de fechar exatamente uma vez (%d closes)", source, len(closes))
	}
	trumps := indexesOfKind(kinds, KindSetTrump)
	if len(trumps) != 1 {
		return fmt.Errorf("%s: 'set_trump' tem de aparecer exatamente uma vez (%d)", source, len(trumps))
	}
	firstPlay := len(kinds)
	for i, kind := range kinds {
		if kind == KindPlay {
			firstPlay = i
			break
		}
	}
	if !(closes[0] < trumps[0] && trumps[0] < firstPlay) {
		return fmt.Errorf("%s: 'set_trump' tem de vir depois do fecho e antes da primeira jogada "+
			"(close=%d set_trump=%d first_play=%d)", source, closes[0], trumps[0], firstPlay)
	}
	for _, kind := range kinds[closes[0]+1:] {
		if kind == KindBid || kind == KindBidPass || kind == KindAuctionCurto ||
			kind == KindAssertLegalBid || kind == KindAssertIllegalBid {
			return fmt.Errorf("%s: lances depois do fecho do leilão: %s", source, kind)
		}
	}
	return nil
}

// isAuctionKind reports whether a step kind belongs to the auction amendment.
func isAuctionKind(kind StepKind) bool {
	for _, candidate := range AuctionKinds {
		if kind == candidate {
			return true
		}
	}
	return false
}

func indexesOfKind(kinds []StepKind, want StepKind) []int {
	out := []int{}
	for i, kind := range kinds {
		if kind == want {
			out = append(out, i)
		}
	}
	return out
}

// LoadScenario reads and parses one fixture file, checking id == file stem.
func LoadScenario(path string) (*Scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	scenario, err := ParseScenario(data, path)
	if err != nil {
		return nil, err
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if scenario.ScenarioID != stem {
		return nil, fmt.Errorf("%s: scenario_id %q não corresponde ao nome do ficheiro", path, scenario.ScenarioID)
	}
	return scenario, nil
}

// ReadCorpus loads every fixture of a game family, sorted by file name.
func ReadCorpus(dir string) ([]*Scenario, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	scenarios := make([]*Scenario, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		scenario, err := LoadScenario(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		scenarios = append(scenarios, scenario)
	}
	return scenarios, nil
}

func isJSONObject(raw json.RawMessage) bool {
	var obj map[string]json.RawMessage
	return json.Unmarshal(raw, &obj) == nil
}

func decodeInt(raw json.RawMessage) (int, error) {
	var number json.Number
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&number); err != nil {
		return 0, err
	}
	value, err := number.Int64()
	if err != nil {
		return 0, fmt.Errorf("tem de ser um inteiro: %w", err)
	}
	return int(value), nil
}

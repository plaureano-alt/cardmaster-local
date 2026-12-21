package sueca

import "sync"

type astrsBot struct{ seed int64 }

var astrsScratch = sync.Pool{New: func() any { return new(astrsWork) }}

// Decide validates the public view and never falls back to another policy.
func (b *astrsBot) Decide(view, legal any) (map[string]any, error) {
	o, err := parseASTRS(view, legal)
	if err != nil {
		return nil, err
	}
	var belief astrsBelief
	if err = buildASTRSBelief(&o, &belief); err != nil {
		return nil, err
	}
	w := astrsScratch.Get().(*astrsWork)
	id, err := chooseASTRS(&o, &belief, w, b.seed)
	*w = astrsWork{} // Do not retain a sampled private deal in pooled storage.
	astrsScratch.Put(w)
	if err != nil {
		return nil, err
	}
	return map[string]any{"play": astrsCardAt(id).String()}, nil
}

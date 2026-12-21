package king

import "encoding/json"

// GobEncode preserves the private auction cursor in trusted room snapshots.
// Encoding only exported fields silently loses the curto and settlement state.
func (a *Auction) GobEncode() ([]byte, error) {
	type public Auction
	return json.Marshal(struct {
		*public
		LastSpoke                                  *int
		CurtoPending, Settled, EightOrNulosRefused bool
	}{(*public)(a), a.lastSpoke, a.curtoPending, a.settled, a.eightOrNulosRefused})
}

// GobDecode restores an auction, including the next speaker and curto gate.
func (a *Auction) GobDecode(data []byte) error {
	type public Auction
	x := struct {
		*public
		LastSpoke                                  *int
		CurtoPending, Settled, EightOrNulosRefused bool
	}{public: (*public)(a)}
	if err := json.Unmarshal(data, &x); err != nil {
		return err
	}
	a.lastSpoke, a.curtoPending, a.settled = x.LastSpoke, x.CurtoPending, x.Settled
	a.eightOrNulosRefused = x.EightOrNulosRefused
	return nil
}

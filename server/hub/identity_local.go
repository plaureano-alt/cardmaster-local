
package hub

// Identity contains only the local occupation's anonymity.
type Identity struct {
	Anonymous bool
}

func (i Identity) isAPI() bool               { return false }
func (i Identity) forJoin() (Identity, bool) { return Identity{Anonymous: true}, false }
func (i Identity) forTransition() Identity   { return Identity{Anonymous: true} }
func (i Identity) RankingAccount() string    { return "" }

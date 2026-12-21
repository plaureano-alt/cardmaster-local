
package bridge

// Assignment is retained only as the inert movement metadata on Round.
type Assignment struct {
	Table  int    `json:"table"`
	Boards []int  `json:"boards"`
	NS     string `json:"ns"`
	EW     string `json:"ew"`
}

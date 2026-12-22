//go:build apple_urlsession

package localengine

import (
	"context"
	"errors"

	"cardmaster-local/server/protocol"
)

func defaultUpstreamFetch(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("upstream fetch requires native URLSession transport")
}

func defaultUpstreamBoard(context.Context, string, string) (protocol.Leaderboard, error) {
	return protocol.Leaderboard{}, errors.New("upstream board requires native URLSession transport")
}

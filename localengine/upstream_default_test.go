//go:build !apple_urlsession

package localengine

import (
	"context"
	"crypto/x509"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

func TestUpstreamBoardTLSValidation(t *testing.T) {
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer c.Close()
		if _, _, err := c.ReadMessage(); err != nil {
			return
		}
		data, _ := protocol.Encode(protocol.Leaderboard{Game: "king", Rows: []protocol.LeaderboardEntry{{Rank: 1, Key: "tls", Rating: 1900}}})
		_ = c.WriteText(data)
	}))
	upstream.Config.ErrorLog = log.New(io.Discard, "", 0)
	upstream.StartTLS()
	defer upstream.Close()
	address := "wss" + strings.TrimPrefix(upstream.URL, "https")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := upstreamBoard(ctx, address, "king", nil); err == nil {
		t.Fatal("accepted an untrusted certificate")
	}
	roots := x509.NewCertPool()
	roots.AddCert(upstream.Certificate())
	board, err := upstreamBoard(ctx, address, "king", roots)
	if err != nil || len(board.Rows) != 1 || board.Rows[0].Key != "tls" {
		t.Fatalf("trusted board: %+v, %v", board, err)
	}
}

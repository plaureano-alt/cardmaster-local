package localengine

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"sync"
	"testing"

	"cardmaster-local/server/protocol"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 20, G: 120, B: 60, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestUpstreamFetchHookOverridesHTTP(t *testing.T) {
	assetName := strings.Repeat("a", 64) + ".png"
	assetURL := "https://example.invalid/magazine-asset/" + assetName
	pngBytes := testPNGBytes(t)

	var mu sync.Mutex
	var seen []string
	s := startTestServer(t, Config{
		UpstreamOrigin: "https://example.invalid",
		UpstreamWS:     "wss://example.invalid/ws",
		UpstreamFetch: func(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
			mu.Lock()
			seen = append(seen, rawURL)
			mu.Unlock()
			switch rawURL {
			case "https://example.invalid/api/home?lang=en", "https://example.invalid/api/home?lang=pt":
				return json.Marshal(map[string]any{
					"clippings": []map[string]string{{"title": "Native", "image": "/magazine-asset/" + assetName}},
				})
			case assetURL:
				return pngBytes, nil
			default:
				t.Fatalf("unexpected upstream fetch URL %q", rawURL)
				return nil, nil
			}
		},
	})

	if done := s.startHomeRefresh(true); done != nil {
		<-done
	}
	resp, err := http.Get(s.URL() + "/api/home?lang=en")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	var home struct {
		Clippings []map[string]string `json:"clippings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&home); err != nil {
		t.Fatal(err)
	}
	if len(home.Clippings) != 1 || home.Clippings[0]["title"] != "Native" {
		t.Fatalf("home = %+v", home)
	}
	if got := home.Clippings[0]["image"]; !strings.HasPrefix(got, "/magazine-asset/") {
		t.Fatalf("expected rewritten cached asset, got %q", got)
	}
	mu.Lock()
	count := len(seen)
	mu.Unlock()
	if count < 3 {
		t.Fatalf("expected at least 3 fetch calls (en, pt, asset), got %d", count)
	}
}

func TestUpstreamBoardHookNormalizesLeaderboard(t *testing.T) {
	rows := make([]protocol.LeaderboardEntry, 12)
	for i := range rows {
		rows[i] = protocol.LeaderboardEntry{Rank: i + 1, Key: "p", Rating: float64(2000 - i)}
	}
	s := startTestServer(t, Config{
		UpstreamOrigin: "https://example.invalid",
		UpstreamWS:     "wss://example.invalid/ws",
		UpstreamBoard: func(ctx context.Context, rawURL, game string) (protocol.Leaderboard, error) {
			if rawURL != "wss://example.invalid/ws" {
				t.Fatalf("rawURL = %q", rawURL)
			}
			return protocol.Leaderboard{
				Game:   game,
				Rows:   rows,
				Me:     "secret-me",
				Window: []protocol.LeaderboardEntry{{Rank: 99, Key: "x"}},
			}, nil
		},
	})

	c := dialTest(t, s)
	sendTest(t, c, `{"v":0,"t":"req_leaderboard","game":"king"}`)
	board := readUntil(t, c, "leaderboard")
	if board["game"] != "king" {
		t.Fatalf("game = %v", board["game"])
	}
	if gotRows, ok := board["rows"].([]any); !ok || len(gotRows) != 10 {
		t.Fatalf("rows len = %v, want 10", board["rows"])
	}
	if _, hasMe := board["me"]; hasMe && board["me"] != "" {
		t.Fatalf("me leaked: %v", board["me"])
	}
	if _, hasWin := board["window"]; hasWin && board["window"] != nil {
		t.Fatalf("window leaked: %v", board["window"])
	}
}

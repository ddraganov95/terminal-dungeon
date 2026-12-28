//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const loadStep = 10 * time.Second // how long each number of players is measured

// TestLoad finds out how many players a running server can take. It only talks
// to the server over the network, as guests, so the server can run anywhere.
// Two players share a game, and all of them keep moving and attacking.
//
//	LOAD_URL=http://localhost:8080 LOAD_PLAYERS=50,100,200 \
//	  go test -tags integration -count=1 -v -run TestLoad ./test/integration/
//
// The game draws a frame every 30 ms. When frames arrive later than that, the
// server (or the network) is full.
func TestLoad(t *testing.T) {
	url := os.Getenv("LOAD_URL")
	if url == "" {
		t.Skip("set LOAD_URL and LOAD_PLAYERS to run the load test")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(stop)

	var players []*loadPlayer
	t.Logf("%8s %12s %12s %12s %12s %8s", "players", "frames/s", "gap p50 ms", "gap p99 ms", "kB/s each", "errors")
	for _, field := range strings.Split(os.Getenv("LOAD_PLAYERS"), ",") {
		want, err := strconv.Atoi(field)
		if err != nil {
			t.Fatalf("LOAD_PLAYERS: %v", err)
		}
		for len(players) < want {
			host, guest := newLoadPlayer(url), newLoadPlayer(url)
			players = append(players, host, guest)
			wg.Go(func() { playTogether(host, guest, stop) })
			time.Sleep(10 * time.Millisecond) // people don't all arrive at once
		}
		time.Sleep(2 * time.Second) // let the new games start
		for _, p := range players {
			p.take()
		}
		time.Sleep(loadStep)

		var gaps []time.Duration
		var received, errs int64
		for _, p := range players {
			g, b := p.take()
			gaps = append(gaps, g...)
			received += b
			errs += p.errors.Load()
		}
		if len(gaps) == 0 {
			t.Fatalf("%d players: no frames arrived, %d errors", want, errs)
		}
		slices.Sort(gaps)
		ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
		perPlayer := loadStep.Seconds() * float64(len(players))
		t.Logf("%8d %12.1f %12.1f %12.1f %12.1f %8d", len(players), float64(len(gaps))/perPlayer,
			ms(gaps[len(gaps)/2]), ms(gaps[len(gaps)*99/100]), float64(received)/1000/perPlayer, errs)
	}
}

type loadPlayer struct {
	url    string
	http   *http.Client
	errors atomic.Int64

	received atomic.Int64 // bytes on the network, so compressed

	mu   sync.Mutex
	gaps []time.Duration // time between two frames
}

type countingConn struct {
	net.Conn
	received *atomic.Int64
}

func (c countingConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.received.Add(int64(n))
	return n, err
}

func newLoadPlayer(url string) *loadPlayer {
	jar, _ := cookiejar.New(nil)
	return &loadPlayer{url: url, http: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

// take returns what was measured since the last call.
func (p *loadPlayer) take() ([]time.Duration, int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	gaps := p.gaps
	p.gaps = nil
	return gaps, p.received.Swap(0)
}

func (p *loadPlayer) post(path string) (string, error) {
	resp, err := p.http.Post(p.url+path, "application/json", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err == nil && resp.StatusCode >= 300 {
		err = fmt.Errorf("POST %s: %s", path, resp.Status)
	}
	return string(body), err
}

// playTogether keeps two players in a shared game, starting a new one whenever
// the game is over, until stop is closed.
func playTogether(host, guest *loadPlayer, stop <-chan struct{}) {
	for _, p := range []*loadPlayer{host, guest} {
		if _, err := p.post("/api/auth/guest"); err != nil {
			p.errors.Add(1)
			return
		}
	}
	for {
		select {
		case <-stop:
			return
		default:
		}
		if err := playOneGame(host, guest, stop); err != nil {
			host.errors.Add(1)
			time.Sleep(time.Second)
		}
	}
}

func playOneGame(host, guest *loadPlayer, stop <-chan struct{}) error {
	body, err := host.post("/api/games")
	if err != nil {
		return err
	}
	var created gameResp
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		return err
	}
	if _, err := guest.post("/api/games/" + created.GameID + "/join"); err != nil {
		return err
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	over := make(chan struct{})
	defer close(over)
	dead := make(chan struct{}, 2)
	for _, p := range []*loadPlayer{host, guest} {
		dialer := websocket.Dialer{
			Jar:               p.http.Jar,
			HandshakeTimeout:  wait,
			EnableCompression: true, // as browsers do
			NetDial: func(network, addr string) (net.Conn, error) {
				conn, err := net.Dial(network, addr)
				return countingConn{conn, &p.received}, err
			},
		}
		conn, _, err := dialer.Dial("ws"+strings.TrimPrefix(p.url, "http")+"/ws?game_id="+created.GameID, nil)
		if err != nil {
			return err
		}
		defer conn.Close()
		wg.Go(func() { p.watch(conn, dead) })
		wg.Go(func() { pressKeys(conn, over) })
	}
	select { // a dead player only gets a small summary, which is no real load
	case <-dead:
	case <-stop:
	}
	return nil
}

// watch reads frames until the connection closes or the player dies.
func (p *loadPlayer) watch(conn *websocket.Conn, dead chan<- struct{}) {
	var last time.Time
	for {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			dead <- struct{}{}
			return
		}
		if !isFrame(string(msg)) {
			continue
		}
		now := time.Now()
		p.mu.Lock()
		if !last.IsZero() {
			p.gaps = append(p.gaps, now.Sub(last))
		}
		p.mu.Unlock()
		last = now
		if bytes.Contains(msg, []byte("GAME OVER")) {
			dead <- struct{}{}
			return
		}
	}
}

// pressKeys holds a random direction for a while and attacks in between, about
// ten keys a second. Space starts the next level.
func pressKeys(conn *websocket.Conn, over <-chan struct{}) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	direction := "w"
	for {
		select {
		case <-over:
			return
		case <-ticker.C:
		}
		key := direction
		switch rand.Intn(8) {
		case 0:
			direction = []string{"w", "a", "s", "d"}[rand.Intn(4)]
		case 1, 2, 3:
			key = "f"
		case 4:
			key = " "
		}
		if conn.WriteMessage(websocket.TextMessage, []byte(key)) != nil {
			return
		}
	}
}

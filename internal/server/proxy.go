package server

import (
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
)

// forwardedHeader marks a request that another game server passed on, so it is
// never passed on twice.
const forwardedHeader = "X-Forwarded-By-Game-Server"

// The game servers are close to each other. A long wait means one is gone.
var gameServerTransport = &http.Transport{
	DialContext:           (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
	ResponseHeaderTimeout: 10 * time.Second,
}

// forwardToGameServer passes the request, which may be a websocket, to the
// server that runs the game. It returns false if that is this server.
func (server *Server) forwardToGameServer(w http.ResponseWriter, r *http.Request, gameID uuid.UUID) bool {
	server.mu.RLock()
	_, isHere := server.activeGames[gameID]
	server.mu.RUnlock()
	if isHere || r.Header.Get(forwardedHeader) != "" {
		return false
	}

	log := requestLogger(r.Context()).With("game_id", gameID)
	host, err := server.db.FetchActiveGameHost(r.Context(), gameID)
	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "Game not found", http.StatusNotFound)
		return true
	}
	if err != nil {
		log.Error("failed to look up game host", "error", err)
		http.Error(w, "Failed to find the game", http.StatusInternalServerError)
		return true
	}
	if host == server.address() {
		return false
	}

	proxy := httputil.ReverseProxy{
		Transport: gameServerTransport,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(&url.URL{Scheme: "http", Host: host})
			p.Out.Host = p.In.Host // the websocket upgrade compares it with Origin
			p.Out.Header["X-Forwarded-For"] = p.In.Header["X-Forwarded-For"]
			p.SetXForwarded()
			p.Out.Header.Set("X-Forwarded-Proto", requestScheme(p.In))
			p.Out.Header.Set(requestIDHeader, requestIDOf(r.Context()))
			p.Out.Header.Set(forwardedHeader, "1")
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			log.Error("game server not reachable", "host", host, "error", err)
			http.Error(w, "The server running this game is not reachable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
	return true
}

# 8. Servers pass players on to the right server

2026-12-28 · [PR #33](https://github.com/ddraganov95/terminal-dungeon/pull/33)

## Situation

A running game lives in the memory of one server. With several servers behind a load balancer, two players who want to share a game can end up on different ones.

## Decision

Any server accepts any player. If their game runs elsewhere, the server looks up where and passes the connection on for as long as they play. Go's standard `httputil.ReverseProxy` does the passing.

A player has one game across all servers. When they connect, the other servers close their older connection.

## What we turned down

- **Sending the browser straight to the right server**, as the first version did. Every server would need its own public address and certificate, and the login cookie doesn't work across addresses.
- **A load balancer that always sends a player to the same server.** It doesn't know which game someone is about to join, so friends would still end up apart.

## What it costs us

- One extra hop for players whose game runs on another server. One round trip between servers in the same data centre took 0.5 ms, and a frame is drawn every 30 ms.
- Those frames cross two servers.
- A game doesn't move. If its server stops, the game is saved and ends.

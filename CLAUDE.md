# Terminal Dungeon

Multiplayer dungeon crawler. The Go server owns all game state, renders each frame to text and streams it over WebSockets to an xterm.js terminal in the browser. PostgreSQL stores players, stats, achievements and chat. See README.md for gameplay, architecture and the HTTP API.

## Commands

Run from the repo root. Config comes from environment variables or `.env` (see README "Running locally").

```sh
go run ./cmd/server migrate         # updates the database; needed first, and after pulling new migrations
go run ./cmd/server                 # serves ./web by a relative path, so run from the root
docker compose up --build                    # server + Postgres in containers, localhost:8080
docker compose --profile multi up --build    # two servers (8080, 8081) for routing between instances

go fmt ./...                        # not bare `gofmt`: the one on PATH may predate Go 1.27
go build ./... && go vet ./...
go vet -tags "integration faultinject" ./...   # also checks the tagged files

go test ./...                                  # unit tests; DB tests skip without TEST_DB_NAME
TEST_DB_NAME=terminal_dungeon_test go test -race ./...
TEST_DB_NAME=terminal_dungeon_test go test -tags integration ./test/integration/
TEST_DB_NAME=terminal_dungeon_test go test -tags "integration faultinject" -run GamePanic ./test/integration/
```

`TEST_DB_NAME` must differ from `DB_NAME`: tests truncate every table.

## Layout

- `cmd/server` entry point (env, logging, signals)
- `internal/server` HTTP API, WebSockets, chat, DB write queue, shutdown
- `internal/game` game loop, levels, entities, combat, enemy AI, achievement engine. Does not import `internal/db`.
- `internal/db` pgx access layer; `internal/db/migrations` Goose migrations (has its own CLAUDE.md)
- `internal/safe` panic-recovering goroutine helpers
- `internal/testutil` test DB helper (`pgtest`), `KnownBug` marker
- `test/integration` end-to-end tests (build tag `integration`)
- `infra/aws.yaml` CloudFormation for the live server; `compose.prod.yaml` runs on it. Merging deploys the game but does not apply the template. All live data is in the RDS `Database`.
- `web/` plain HTML/CSS/JS client, no build step (has its own CLAUDE.md)

## Conventions

- Go 1.27. Module name is `unnamed-game`.
- Keep dependencies few: standard library first (UUIDs come from the standard library `uuid` package). Ask before adding a module.
- Files are LF (`.gitattributes` enforces it). Run `go fmt` on the Go code you change.
- Goroutines that run game or request work start with `safe.Go`, and long-running loops wrap each item in `safe.Call`, so a panic ends only that game or event. A bare `go` is fine only for small plumbing (waiting on a WaitGroup or a context).
- One game = one game-loop goroutine. Each player connection has a reader goroutine (`readPlayerInputs`) and a frame-writer goroutine; they send input to the loop with `Game.SendEvent` (never write to `EventChan` directly; add a reply channel when an answer is needed), and the loop processes them in order for every player on its tick. Don't change game state from other goroutines. The few existing exceptions (`IdleTick`, `Destroy`, `Validate`, frame-stream setup) take `Game.Mu`; the loop holds it for the whole tick.
- Sends to players must not block the loop: frames go out with a non-blocking send.
- Errors: wrap with `fmt.Errorf("...: %w", err)`. New error strings are lowercase with no trailing punctuation.
- Logging is `log/slog` (JSON):
  - Log an error once, where it is handled (usually the handler), not again in the DB layer.
  - Lifecycle lines carry `game_id`, `player_id` and `conn_id` so one game can be followed through the logs.
  - Chat text is logged only at debug level. No per-tick or per-keypress lines.
- SQL lives in `internal/db`. Multi-step writes use PL/pgSQL functions (defined in the migrations, called with `QueryOne` / `CallFunction`), pgx batches or `COPY`, inside one transaction.

## Working rules

Make the smallest change that does the job.

- Change only what the task needs. No drive-by refactors, renames or reformatting of code you aren't otherwise touching; suggest them separately instead.
- If you need to touch files the task didn't point to, say which and why before continuing.
- If the change needs a new file, type or exported function, say why before adding it.
- Reuse an existing function or pattern before writing a new one. No options, parameters or interfaces the task doesn't need now.
- Don't extract a helper that has one caller, unless its name makes the caller clearer.
- Validate input once, at the boundary that owns it (HTTP handler, WebSocket reader). Don't re-check it inside `internal/game` or guard against states that can't happen.
- Before adding complexity for a speculative race or security case, describe the failure mode, how likely it is and what it costs, and ask first.
- Comments explain non-obvious reasons and constraints in plain sentences, not what the next line does (see `internal/safe/safe.go`).
- Never print `.env` contents or commit it; it holds DB credentials.

## Testing

- Fixing a bug: first write a test that fails because of it, then fix it. A bug you find but don't fix gets a test that calls `testutil.KnownBug` (skipped unless `RUN_KNOWN_BUGS=1`). Never delete or skip a failing test to get the suite green.
- Flaky test: find and fix the cause. No retries, no longer sleeps.
- Standard library `testing` only (no testify). No `t.Parallel`: DB tests share one database.
- Tests that start game or server goroutines check for leaks with `goleak.VerifyNone`.
- Reuse the helpers instead of writing new setup:
  - `internal/game/testhelpers_test.go`: `newTestGame`, `addPlayerAt`, `addEnemyAt`, `addWallAt`, `press`, `fakeServer`, `withTimeout`
  - `internal/server/helpers_test.go`: `newTestEnv`, `client.do` / `createGame` / `join` / `dial`, `wsConn.waitFor`, `waitUntil`
  - `internal/testutil/pgtest`: `Open`, `Reset`
- Test the real code. A fake is fine only at a channel boundary (as `fakeServer` is); don't copy production logic into a test.

## Done means

Before calling a change finished:

1. `go fmt ./...` leaves no changes.
2. `go build ./... && go vet ./...`, plus `go vet -tags "integration faultinject" ./...` if tagged files changed.
3. `go test ./...`. If `TEST_DB_NAME` is set and the change touches game, server or db code, also the `-race` run and the integration suite.
4. Say which checks ran and which were skipped and why (for example "no test DB").

## Git and pull requests

- Work on a topic branch: short and hyphenated, `fix/...` for bug fixes (`graceful-shutdown`, `fix/level-invariants-flake`). Never commit to `main`.
- Commit messages: imperative subject of at most ~72 characters. The body explains why (symptom, cause, fix) and then lists the changes as bullets. One topic per commit. Good examples: `2855aa7`, `3688f97`.
- You may push the branch and open a PR: one logical change per PR, and the description says what changed and how it was tested. Never merge, force-push or use `--no-verify`.

## Roadmap

Done one part at a time, each with its own plan and PR. Don't start an item unasked. Remove it from the list when it is done.

- Review the staticcheck, gosec and govulncheck findings, then make the CI `analysis` job blocking (it only reports for now).
- Fix joining a game on another server: `HandleWebSocket` ignores the `game_id` it is sent, so a redirected player has no session there and lands back in the lobby.
- Drop the default of `users.user_id` in a migration, once the Cognito login is live. The version before it still relies on the default.
- Left over from PR #8: blocking DB work and `g.GameChat <-` sends in the game event listener; lobby chat over 70 characters is dropped silently; a player can have sessions on two servers at once.
- Performance tests for the batch writes after a player disconnects and after a game ends.
- Claude-written messages for global achievement announcements, using the Claude SDK.
- `HandleWebSocket` reads the shared game maps without `server.mu` (`FindGameByPlayerId`). Go can stop the whole process for that.
- Chat messages can carry terminal control codes to other players' screens.
- An achievement event that arrives just after a player quits is skipped ("achievement player session not found"), so the last moment's progress may be lost.
- The lobby redirects to `/offline.html` when the server is down, but that page doesn't exist.
- Login follow-ups: limit how many guests or logins one address can create; turn a guest into a full account; delete my account; change my name; send login emails through Amazon SES if Cognito's daily cap is reached.
- More than one server on AWS (load balancer, auto scaling). Servers pass game connections to each other instead of redirecting players, and a player has one active game across all servers (the newest wins).

## Gotchas

- The server doesn't change the schema and refuses to start while migrations are pending. A deploy runs `server migrate` while the old version is still serving, so a migration must also work with the version before it.
- The achievement catalog is loaded once at startup. New or changed achievement rows need a restart.
- `faultinject` adds a chat command that panics the game loop. Never add that tag to a normal build.
- `users.user_id` is the Cognito user ID. Recreating the user pool would orphan every player. Never store or log emails; Cognito keeps them.
- Routes for players are wrapped in `requirePlayer`, which passes the checked session user to the handler. Nothing else from the request says who the player is.

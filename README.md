# Terminal Dungeon

[![CI/CD](https://github.com/ddraganov95/terminal-dungeon/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/ddraganov95/terminal-dungeon/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A real-time, two-player co-op dungeon crawler, written in Go, that runs entirely on the server and plays in the browser as a terminal.

**▶ [Play it now](https://terminal-dungeon.duckdns.org)**: "Play as guest" needs no account. You need a keyboard and a wide screen.

![Gameplay](docs/game-demo.gif)

[Watch the 1-minute demo (MP4)](docs/game-demo.mp4)

The Go server owns all game state. It simulates each game in its own goroutines, renders every frame to text, and streams the frames over WebSockets to an [xterm.js](https://xtermjs.org/) terminal in the browser. The browser only sends back keystrokes. Player profiles, stats, achievements, leaderboards and chat are stored in PostgreSQL.

## Highlights

- **Server-side game loop:** 33 ticks a second per game. Players' input goes through a queue, and a slow client can't stall the game. [How it works](#game-loop)
- **Failures stay small:** a crash in one game ends only that game, with its players' progress saved. On shutdown, players' progress is saved before the server stops. [Resilience](#resilience)
- **Real accounts:** Amazon Cognito with email or Google (OAuth with PKCE), and guests with one click. The game never sees a password. [Login](#login)
- **Achievements as data:** a new one is a database row with AND/OR requirements, not new code. [Achievement engine](#achievement-engine)
- **Tested against the real thing:** unit, race-detector and end-to-end tests with real servers and a real PostgreSQL, on every pull request. [Tests](#tests)
- **Measured under load:** one small AWS server (t3.micro, 2 vCPU, 1 GB) runs 100 players in 50 games at the full 33 frames a second. [Performance](#performance)
- **Scales out:** players on different servers share a game. With a load balancer and two bigger servers, the second one added by auto scaling, the live site ran 450 players at 33 frames a second. [Load test](#with-the-extra-servers)
- **Announcements written by Claude:** a new joke for every big achievement, and a standby message if the AI is slow or down. [Announcements](#announcements-written-by-claude)
- **Deployed automatically:** each merge that passes CI goes live on AWS, which is described in CloudFormation. [Deployment](#deployment)

## Gameplay

- **Co-op.** Up to 2 players per game. Players create a game from the lobby and share its ID; the other player joins with that ID.
- **Procedural levels.** Each level is a 100×50 map with randomly placed wall zones. Spawn points are chosen only from cells that have a clear path out, so players are never boxed in.
- **Enemies.** Each enemy type has its own stats and attack, and the enemy mix scales with the players' average level:
  - Goblin: melee.
  - Archer: ranged arrows, appears from player level 4.
  - Imp: spell projectiles, appears from player level 8.

  Enemies chase players within their aggro range, using 8-directional BFS pathfinding around walls.
- **Progression.** Killing enemies gives XP. Players level up (to a maximum of 100) and unlock new attacks:

  | Attack | Unlocks at | Behaviour |
  |---|---|---|
  | Basic | level 1 | Melee hit on the adjacent tile |
  | Arrow | level 3 | Ranged projectile |
  | Spell | level 15 | Ranged projectile |
  | Orb | level 35 | A slow projectile that fires arrows sideways as it travels and bursts in all 8 directions when it ends |

- **Levels and score.** Clearing every enemy ends the level and starts an intermission; any player still alive can start the next level. Each cleared level raises the score multiplier by 10%. The game is over when every player is dead.
- **In-game chat.** Players can talk to their own game or to the global channel without leaving the game.
- **Idle handling.** Players who are AFK for 2 minutes are disconnected. A game with no active players is closed after 3 minutes.

### Screens

<p align="center">
  <img src="docs/game_thumbnail.png" alt="A level in progress" width="600">
</p>

The bar along the top shows ❤ health, ⚔ equipped attack, ✦ XP towards the next level, ᛟ player level, ⚑ dungeon level and ★ score. On the map, `⊗` is a player, `¶` a goblin, `★` an archer, `i` an imp and `#` a wall.

<p align="center">
  <img src="docs/intermission.png" alt="Level complete summary" width="450">
</p>

Clearing a level shows a summary of the run so far, and any player still alive can press Space to continue.

| Achievements | Leaderboard |
|---|---|
| ![Achievements tab](docs/achievements.png) | ![Leaderboard tab](docs/leaderboard.png) |

### Controls

| Key | Action | Rebindable |
|---|---|---|
| `W` `A` `S` `D` | Move | yes |
| `F` | Attack | yes |
| `E` | Switch attack | yes |
| `Q` | Quit game | yes |
| `Space` | Start the next level (during intermission) | no |
| `C` | Copy the game ID to the clipboard | no |
| `Enter` | Open chat / send message. Start a message with `/1` for game chat or `/2` for global chat | no |

Each player's keybinds are saved to their profile from the lobby's configuration tab. The server rejects keys that are reserved, bound twice, or longer than one character.

### Lobby

- **Profile:** lifetime totals (kills, XP, damage dealt and taken, deaths, levels completed, play time) and highest level.
- **Achievements:** progress and unlocked achievements.
- **Leaderboard:** ranked by highest score, with paging. It opens on the page that contains the current player.
- **Global chat:** shared by every lobby and every game on every server instance. Unlocking some achievements announces it here, in a line written by Claude.

## Architecture

```mermaid
flowchart LR
    subgraph Browser
        L[Lobby<br/>HTML + JS]
        T[Game screen<br/>xterm.js]
    end

    subgraph Server["Go server (one or more instances)"]
        H[HTTP API<br/>+ request logging]
        WS[WebSocket handlers]
        subgraph Game["Per game"]
            GL[Game loop<br/>30 ms tick]
            IC[Idle checker]
            AE[Achievement engine]
        end
        Q[DB write queue]
        LS[LISTEN/NOTIFY<br/>listener]
    end

    PG[(PostgreSQL)]

    L -- REST --> H
    L -- global chat WS --> WS
    T -- keystrokes --> WS
    WS -- rendered frames --> T
    WS <--> GL
    GL --> AE
    H --> PG
    Q --> PG
    PG -- NOTIFY --> LS
    LS --> WS
```

### Game loop

- **Goroutines.** Each game runs two goroutines: the game loop and an idle checker. The server runs a third that handles events coming out of the game, such as saving a player who disconnected or broadcasting chat.
- **The tick.** Each 30 ms tick runs under the game's mutex. In order, it processes queued input events, updates players, projectiles, enemies and effects, checks for a win or loss, and renders one frame for each player.
- **Input and output.** Input reaches the loop through a bounded channel. Frames leave through a per-player channel with a non-blocking send, so a slow client can't stall the game.
- **Request/reply events.** Connecting a player is sent to the loop as an event with a reply channel. The loop then makes the authoritative capacity check, which avoids races between two players joining at the same moment.
- **Reconnects.** Each WebSocket gets a connection ID. After a page refresh, the old socket closing can't disconnect the new session.

### Login

- **Accounts.** Amazon Cognito holds emails and passwords and serves the login pages; the game never sees either. The server runs the OAuth authorization code flow with PKCE, reads the Cognito user ID from the answer and drops the tokens. That ID is the player's `user_id`.
- **One account per email.** A small Lambda function (`AccountLinker` in `infra/aws.yaml`) links a Google login to the account with the same verified email. Cognito always fails the login that creates the link, so the server repeats it once.
- **Sessions.** The cookie holds a random token. PostgreSQL stores only its hash, so any instance can check it and a leaked table can't be used to log in. Sessions last 7 days.
- **Names.** Picked once, after the first login. They are unique regardless of case.
- **Guests.** One click creates `Guest-48213`. Guests are not ranked, and are deleted about a week later.

### Achievement engine

- Achievements are data, not code. Each one is a row whose JSONB requirements look like `{"group_id": 1, "req_type": "kill:goblin", "target_value": 10}`.
- At startup the server loads the catalog and builds an inverted index from event key (`kill:goblin`, `TIME:level_speedrun`, …) to the requirements that event can advance.
- Requirements in the same group must all be met (AND); meeting any one group unlocks the achievement (OR). For example, *Beginner Slayer* is "kill 10 goblins OR 1 archer", and *Speedy Goblin Slayer* is "clear a level in under 60 seconds AND kill 3 goblins". Progress within a group is a bitmask, so "is this group complete?" is a single integer comparison.
- Events are counted inside the game loop, so a save that follows always includes them.

### Announcements written by Claude

Some achievements are announced to everyone. Claude Haiku 5.5 writes a new line each time, such as `[Achievement]: Rook-7 has ruined goblin family reunions.`

- The request runs in the background, so the game and the chat never wait for it.
- The line is used only if it names the player, fits the chat and is a single line. Otherwise, or if Claude doesn't answer within 5 seconds, players get one of five standby messages.
- Claude gets the player's name and the achievement, nothing else.

### Persistence

- **Schema.** Versioned [Goose](https://github.com/pressly/goose) migrations, embedded in the binary with `go:embed`. `server migrate` applies the pending ones, each in its own transaction and under a Postgres lock. The server itself never changes the schema and refuses to start while migrations are pending.
- **Triggers.** Database triggers create default stat rows and add achievement points.
- **Saving a session.** Each disconnect saves only what changed since the last save. Stats and achievement progress go to the database in a single transaction, sent as one pgx batch, so a player who quits and rejoins is not counted twice.
- **Game events.** The game's event log is bulk-inserted with `COPY`. When a game ends, finalising its row, its stats and its remaining events happens in one transaction.
- **Background writes.** Writes that don't need to block a request, such as chat messages, go through a bounded queue with a single worker. If the queue is full, the write is dropped and logged rather than blocking the caller.

### Running more than one instance

- Each game runs on one instance, and its row records that instance's address. An instance that gets a request for a game it doesn't run passes it on, including the WebSocket, so players on different instances can share a game and any load balancer works, without sticky sessions.
- Global chat and achievement announcements go through PostgreSQL `LISTEN/NOTIFY`, so they reach players on every instance.
- A player has one game across all instances. When they connect, the other instances hear about it through `NOTIFY` and close their older connection.
- A game doesn't move: if its instance stops, the game is saved and ends.
- If the listener connection drops, it reconnects with exponential backoff (1 s to 30 s).

### Resilience

- **Panics.** Game and request goroutines run under panic recovery. A panic inside a game ends only that game, through the normal destroy path: players are disconnected, their sessions are saved and the game's row is finalised. The server and other games keep running.
- **Graceful shutdown.** On `SIGINT`/`SIGTERM` the server shuts down in stages under one 25 s deadline:
  1. Stop accepting HTTP.
  2. Close lobby sockets.
  3. End all games in parallel, saving their players.
  4. Wait for in-flight saves.
  5. Drain the DB write queue.

  A second signal kills the process immediately.
- **Offline page.** On the first visit the browser saves a small page (`web/offline.html`, through the service worker `web/sw.js`) and shows it when the server doesn't answer. It lets the player back in when the server returns.

  The first idea was CloudFront in front of the site with the page in S3, which would also reach people on their first visit. CloudFront itself would be free, but it needs a domain whose DNS can point to it. The free DuckDNS address can't, and this project has no budget for a domain.
- **Logging.** Structured JSON logs via `log/slog`. Every request gets one log line with a request ID (taken from `X-Request-ID` when the client sends a safe one), route, status, duration and client IP. A WebSocket is logged once, at upgrade.

## Tech stack

- **Backend:** Go 1.27, standard library `net/http` routing, [gorilla/websocket](https://github.com/gorilla/websocket), [pgx v5](https://github.com/jackc/pgx), [Goose](https://github.com/pressly/goose), [Claude Go SDK](https://github.com/anthropics/anthropic-sdk-go)
- **Database:** PostgreSQL (PL/pgSQL functions, triggers, JSONB, window functions, `LISTEN/NOTIFY`)
- **Frontend:** plain HTML, CSS and JavaScript, [xterm.js](https://xtermjs.org/)
- **Testing:** Go `testing`, `-race`, [goleak](https://github.com/uber-go/goleak), staticcheck, gosec, govulncheck
- **Infrastructure:** Docker, GitHub Actions, AWS (EC2, RDS, ECR, Cognito, Lambda, CloudFormation), Caddy

## Project layout

```
cmd/server/          entry point: env, logging, signal handling
internal/server/     HTTP API, WebSockets, chat, DB write queue, shutdown, request logging
internal/game/       game loop, levels, entities, combat, enemies/AI, achievement engine
internal/db/         PostgreSQL access layer
internal/db/migrations/  Goose migrations: tables, functions, triggers, seeds, indexes (embedded)
internal/safe/       panic-recovering goroutine helpers
internal/logging/    JSON slog setup
internal/testutil/   test database helper, known-bug marker
test/integration/    end-to-end tests against real servers and Postgres
web/                 browser client (login, lobby, game screen)
infra/aws.yaml       CloudFormation template for the live server
.github/workflows/   CI and deployment
```

## Running locally

**Requirements:** Go 1.27+ and a running PostgreSQL server.

1. Create an empty database.
2. Configure the server through environment variables or a `.env` file in the repo root:

   | Variable | Default | Purpose |
   |---|---|---|
   | `DB_HOST` | `localhost` | |
   | `DB_PORT` | `5432` | |
   | `DB_USER` | `dungeon_admin` | |
   | `DB_PASSWORD` | `secretpassword123` | |
   | `DB_NAME` | `terminal_dungeon` | |
   | `DB_SSLMODE` | `disable` | |
   | `HOST` | `localhost` | Address where the other instances reach this one |
   | `PORT` | `8080` | HTTP port |
   | `COGNITO_DOMAIN`, `COGNITO_ISSUER`, `COGNITO_CLIENT_ID` | | Outputs of the AWS stack. Without them only guests can play |
   | `ANTHROPIC_API_KEY` | | Lets Claude write the global achievement announcements. Without it, one of five standby messages is used |
   | `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

3. Create the schema and the seed achievements. Run this again after pulling new migrations:

   ```sh
   go run ./cmd/server migrate
   ```

4. Start the server from the repo root (static files are served from `./web`):

   ```sh
   go run ./cmd/server
   ```

5. Open http://localhost:8080 and play as a guest, or log in if Cognito is configured. Cognito accepts `localhost` only on port 8080.

## Running with Docker

Needs only Docker with Compose. PostgreSQL 16 runs in its own container with its own volume. `DB_PASSWORD`, `COGNITO_*` and `ANTHROPIC_API_KEY` are used if `.env` sets them; the other `.env` values are not.

```sh
docker compose up --build                    # one server: http://localhost:8080
docker compose --profile multi up --build    # two servers sharing one database: ports 8080 and 8081
docker compose --profile multi down          # stop and remove the containers; add -v to delete the data too
```

To try routing between servers, create a game on one port and join it from the other: both players play the same game, each on their own port. Use two browser profiles for two players: `localhost:8080` and `localhost:8081` share cookies, so one profile is one player.

To use a database volume you already have (PostgreSQL 16), stop the container that uses it and create `compose.override.yaml`, which Compose picks up automatically and git ignores. `DB_PASSWORD` in `.env` must be that database's password.

```yaml
services:
  db:
    # Lets `go run ./cmd/server` use this database too. It also stops the old
    # container from starting on the same volume, which would corrupt the data.
    ports: ["5432:5432"]
volumes:
  db-data:
    external: true   # never deleted by `down -v`
    name: your-volume-name
```

## Deployment

The game runs at https://terminal-dungeon.duckdns.org on one small EC2 server, with Caddy in front for HTTPS and PostgreSQL on Amazon RDS.

> **Why only one server?** The game can run on several servers at once ([how](#running-more-than-one-instance)), but the live site runs on the AWS free tier, where a load balancer and extra servers would use up the credits within weeks. So one small server is always on, to keep the cost down, and the bigger setup below is started only when it is needed.

### More servers on demand

`infra/scale.yaml` adds a load balancer and one or two bigger servers for a few hours. The **Scale** workflow on GitHub starts and stops it.

```mermaid
flowchart LR
    B[Browser] -- HTTPS --> C[Caddy on the<br/>small server]
    C -- extra servers off --> G[Game on the<br/>small server]
    C -- extra servers on --> LB[Load balancer]
    LB --> S1[Bigger server 1]
    LB --> S2[Bigger server 2<br/>added when CPU passes 50%]
    G & S1 & S2 --> DB[(PostgreSQL)]
```

- Players keep the same address. Caddy checks every 2 seconds whether the load balancer answers. If it does, players go there, otherwise to the small server.
- The extra servers are [Spot instances](https://aws.amazon.com/ec2/spot/), spare capacity at a fraction of the price.
- A timer inside AWS deletes everything after the chosen number of hours, and tries again every 15 minutes until it is gone. Games on the extra servers are saved and end.
- All traffic still enters through the small server, so it stays a single point of failure.

### The live server

- `infra/aws.yaml` is the CloudFormation template: server, fixed IP, firewall, database, accounts and permissions.
- `compose.prod.yaml` is what runs on the server.
- Each merge to `main` that passes CI publishes the image and deploys it. A deploy ends running games and interrupts the site for a few seconds. It applies database migrations first; if one fails, the old version keeps running.
- RDS holds all the data, is reachable only from the server, and keeps 1 day of automatic backups (the AWS Free plan refuses 7), so take a manual snapshot before risky changes. The server holds none, so it can be replaced; re-run the last deploy job afterwards.

Merging does not apply the template. To create or update the AWS side:

```sh
aws cloudformation deploy --stack-name terminal-dungeon --template-file infra/aws.yaml \
  --capabilities CAPABILITY_IAM --region eu-north-1 --profile dungeon
```

Google sign-in needs `--parameter-overrides GoogleClientId=... GoogleClientSecret=...` once; later updates keep the values. The top of the template lists what has to exist first. GitHub needs the secrets `AWS_ROLE_ARN` (push images) and `AWS_DEPLOY_ROLE_ARN` (deploy).

## Tests

```sh
# Unit tests. Tests that need Postgres are skipped.
go test ./...

# Include the database-backed tests. TEST_DB_NAME must differ from DB_NAME:
# tests truncate tables. The test database is created if missing.
TEST_DB_NAME=terminal_dungeon_test go test -race ./...

# End-to-end: real servers, real Postgres, driven over HTTP and WebSockets.
# Covers full sessions, two-player chat, achievement announcements,
# routing between two instances, and graceful shutdown.
TEST_DB_NAME=terminal_dungeon_test go test -tags integration ./test/integration/

# Crash a live game on purpose and check that only that game ends.
TEST_DB_NAME=terminal_dungeon_test go test -tags "integration faultinject" -run GamePanic ./test/integration/

# Soak test: many users in many games doing random things concurrently.
SOAK_SECONDS=30 TEST_DB_NAME=terminal_dungeon_test go test -tags integration -run Soak ./test/integration/
```

Other notes:

- Test packages that share the test database take turns through a Postgres advisory lock, so `go test ./...` can run them in parallel safely.
- Tests that reproduce a known, unfixed bug are skipped unless `RUN_KNOWN_BUGS=1`.
- Set `GAME_TEST_LOGS=1` to see server logs during integration tests.
- The `faultinject` build tag adds a chat command that panics the game loop. It is never compiled into a normal build.

## Performance

### Live server

Bots played on the live site over HTTPS, two per game, moving and attacking all the time. The site runs on one t3.micro (2 vCPU, 1 GB) with a db.t4g.micro database. The game sends 33.3 frames a second, 30 ms apart.

| Players | Frames per second | Slowest 1% of gaps between frames | Failed requests |
|---|---|---|---|
| 26 | 33.3 | 33 ms | 0 |
| 50 | 33.3 | 36 ms | 0 |
| 100 | 33.1 | 53 ms | 0 |
| 150 | 28.0 | 170 ms | 0 |

- **The CPU is the limit.** Each player costs about 2% of one vCPU and 20 kB/s of traffic. Compression makes the frames about 24 times smaller.
- **100 players is a peak, not an all-day load.** A t3.micro runs at full speed only while it has CPU credits: by calculation, about 2.5 hours with 100 players when they are full. Around 10 players can play non-stop without using them up.

### With the extra servers

The same bots at the same address, with the [extra servers](#more-servers-on-demand) running (c7i-flex.large, 2 vCPU and 4 GB each).

| Players | One extra server | Slowest 1% of gaps | Two extra servers | Slowest 1% of gaps |
|---|---|---|---|---|
| 200 | 33.0 fps | 42 ms | 33.3 fps | 33 ms |
| 250 | 33.1 fps | 58 ms | | |
| 300 | 30.5 fps | 119 ms | 33.2 fps | 57 ms |
| 400 | 22.7 fps | 208 ms | 32.9 fps | 138 ms |
| 450 | 20.3 fps | 235 ms | 33.1 fps | 154 ms |
| 550 | | | 31.1 fps | 202 ms |

No requests failed, except 52 at 500 players on one server, which is twice what it can take.

- **Auto scaling:** with 250 to 500 players on one server, AWS added the second about 3 minutes after the CPU passed 50%. Games stay on the server they started on, so only new games use it.
- **Servers in the same data centre are 0.5 ms apart** (one round trip), so playing a game that runs on another server isn't noticeable.
- **What 1,000 players would take, by calculation, not tested:** four to five of these servers, and a bigger entrance. The small server that all traffic passes through used 48% of its CPU at 450 players, so it would be full at about 900. The account's current AWS limits allow two extra servers.

### Database

Measured with 100,000 players, 20,000 games and 1 million game events, on PostgreSQL 16 limited to two threads of a desktop CPU (Ryzen 5 7600X) and 1 GB of memory. "Typical" is the median and "slowest 1%" the 99th percentile with one client; the last column is with 20 clients at once.

| Operation | Typical | Slowest 1% | Calls per second |
|---|---|---|---|
| Check a login session (every request) | 0.3 ms | 0.4 ms | 20,600 |
| Load a profile | 0.3 ms | 0.4 ms | 18,200 |
| Load achievements | 0.3 ms | 0.5 ms | 14,700 |
| Create a game | 0.8 ms | 1.0 ms | 10,300 |
| Send a global chat message | 0.8 ms | 0.9 ms | 1,800 |
| Save a player's session: stats and 5 achievements, one transaction | 1.5 ms | 2.0 ms | 4,100 |
| Save a finished game: result, stats and 50 events, one transaction | 2.5 ms | 3.1 ms | 1,300 |
| First leaderboard page | 3.3 ms | 4.1 ms | 620 |
| Leaderboard page with your own rank | 15 ms | 29 ms | 110 |

These tests found a slow leaderboard: it sorted every player on each request, which took 74 ms for the first page. Now it reads only an index.

```sh
# Every database operation, about a minute. Wipes TEST_DB_NAME, like the tests.
TEST_DB_NAME=terminal_dungeon_test go test -run '^$' -bench Database -benchtime 500ms ./internal/db

# How many players a running server can take. Creates guests on that server.
LOAD_URL=http://localhost:8080 LOAD_PLAYERS=50,100,200 \
  go test -tags integration -count=1 -v -run 'TestLoad$' ./test/integration/
```

## HTTP API

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/auth/login` | Start a Cognito login (redirect) |
| `GET` | `/api/auth/callback` | Where Cognito returns to; sets the session cookie |
| `POST` | `/api/auth/guest` | Create a guest; sets the session cookie |
| `POST` | `/api/auth/logout` | End the session |
| `GET` | `/api/auth/me` | Who is logged in. An empty `player_id` means no name yet |
| `POST` | `/api/users` | Pick a name after the first login |
| `GET` | `/api/users/me` | Profile and lifetime stats |
| `GET` | `/api/users/me/achievements` | Achievement progress |
| `GET` | `/api/users/me/leaderboard` | Leaderboard page containing the current player |
| `GET` / `PUT` | `/api/users/me/config` | Keybinds and settings |
| `GET` | `/api/leaderboard?page=N` | Leaderboard page |
| `POST` | `/api/games` | Create a game |
| `POST` | `/api/games/{id}/join` | Join a game, on whichever instance runs it |
| `GET` | `/ws?game_id=ID` | Game WebSocket (frames out, keystrokes in) |
| `GET` | `/ws/global-chat` | Lobby chat WebSocket |

## Roadmap

- Turn a guest into a full account, delete an account, change a name

The full working list is in [CLAUDE.md](CLAUDE.md#roadmap).

## License

[MIT](LICENSE)

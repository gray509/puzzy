# Puzzy — Technical Specification

**Version:** 1.0 (draft)
**Status:** Approved architecture, pre-implementation
**Date:** 2026-09-01

---

## 1. Overview

Puzzy is a self-hosted, lightweight web platform for casual games and puzzles —
think wordle, solitaire, word search, chess, and checkers. It ships as a single
Docker container, runs on any cheap VPS (or home server), and supports both
solo play and (in phase 2) turn-based multiplayer between registered users.

### 1.1 Goals

- **Single-artifact deployment.** One static Go binary serving the SPA, API,
  and (later) WebSockets. One SQLite file for state. One Docker image ~20 MB.
- **Small resource footprint.** Target: < 64 MB RAM at idle, < 128 MB under
  50 concurrent players. Runs comfortably on a 1-vCPU / 1 GB VPS.
- **Pluggable games.** Adding a game is a well-defined module: a frontend
  bundle plus a small Go package implementing a common interface. No core
  changes required.
- **Solo-first.** Every game is playable alone on day one. Multiplayer is an
  additive layer (phase 2), not a foundational constraint.
- **Server-verified fairness.** Daily challenge secrets live server-side;
  solo scores are validated server-side before entering leaderboards.

### 1.2 Non-goals

- Real-time action games (twitch gameplay, physics). Turn-based only.
- Native mobile apps. The frontend is a responsive web app / installable PWA.
- Email flows, OAuth, password recovery email. Username + password only
  (an operator-run CLI can reset a password).
- Microservices, message queues, Redis, Postgres. One process, one database.
- Horizontal scaling beyond a single node. SQLite + one binary is the ceiling
  by design (thousands of daily users are fine).

### 1.3 Target games

| Game | Mode | Phase | Notes |
|---|---|---|---|
| Wordle (daily) | Solo | 1 | Server-held word of the day |
| Solitaire (Klondike) | Solo | 1 | Seeded deals, replay-validated |
| Word search | Solo | 1 | Seeded grids from a word bank |
| Chess | Multiplayer (turn-based) | 2 | Server-authoritative, invites |
| Checkers | Multiplayer (turn-based) | 2 | Same MP infrastructure |
| Sudoku, 2048, Minesweeper | Solo | 3 | Stretch, same engine |

---

## 2. Architecture

```
                    ┌──────────────────────────────────────────────┐
                    │                 Browser                      │
                    │  Preact SPA (game UIs, stats, auth screens)  │
                    │  Local game logic for solo play              │
                    └───────────┬──────────────────────┬───────────┘
                                │ HTTPS (static + REST) │ WSS (phase 2)
                    ┌───────────▼──────────────────────▼───────────┐
                    │  Caddy (optional) — TLS, same-origin proxy   │
                    └───────────┬──────────────────────┬───────────┘
                                │                      │
┌───────────────────────────────▼──────────────────────▼───────────┐
│                     puzzy (Go static binary)                     │
│  ┌────────────┐  ┌──────────────┐  ┌───────────────────────────┐ │
│  │ /          │  │ /api/*       │  │ /ws (phase 2)             │ │
│  │ embedded   │  │ chi router   │  │ hub: rooms, turn relay,   │ │
│  │ web/dist   │  │ auth, games, │  │ server-authoritative move │ │
│  │ (go:embed) │  │ stats, daily │  │ validation                │ │
│  └────────────┘  └──────┬───────┘  └─────────────┬─────────────┘ │
│                         │                        │               │
│  ┌──────────────────────▼────────────────────────▼─────────────┐ │
│  │ store: SQLite (WAL) — users, sessions, results, matches     │ │
│  │ games: registry — per-game packages (rules, seeds, validate)│ │
│  └─────────────────────────────────────────────────────────────┘ │
└──────────────────────────────┬───────────────────────────────────┘
                               │ single volume
                     ┌─────────▼─────────┐
                     │  /data/puzzy.db   │
                     │  (SQLite + WAL)   │
                     └───────────────────┘
```

Key property: **the browser is the rendering engine; the server is the source
of truth.** For solo games, the client runs game logic locally for snappy UX,
but every scored outcome is re-derived or bounds-checked by the server before
it is persisted.

### 2.1 Repository layout

```
puzzy/
├── cmd/puzzy/main.go          # wiring: config, store, router, hub, serve
├── internal/
│   ├── config/                # env parsing, defaults
│   ├── api/                   # chi routes, handlers, middleware
│   ├── auth/                  # argon2id hashing, session issue/verify
│   ├── store/                 # SQLite access layer, migrations
│   ├── games/                 # registry + shared Game interface
│   │   ├── registry.go
│   │   ├── wordle/            # word bank, daily pick, guess evaluation
│   │   ├── solitaire/         # seeded deal, move-legality, replay check
│   │   └── wordsearch/        # seeded grid generation, validation
│   ├── hub/                   # phase 2: WebSocket rooms, match lifecycle
│   └── httpx/                 # writeJSON, errors, middleware helpers
├── web/                       # Preact + Vite + TypeScript
│   ├── src/
│   │   ├── lib/               # api client, seeded PRNG, shared UI
│   │   ├── screens/           # home, profile, leaderboards, login
│   │   └── games/
│   │       ├── wordle/
│   │       ├── solitaire/
│   │       └── wordsearch/
│   └── dist/                  # build output; synced into
│                              # internal/httpx/dist by Makefile/Dockerfile
│                              # (go:embed cannot traverse parent dirs), then
│                              # embedded by the httpx package
├── docs/TECH_SPEC.md
├── Dockerfile
├── docker-compose.yml         # app + optional Caddy
└── Makefile                   # dev, build, test, lint shortcuts
```

---

## 3. Tech stack & rationale

| Layer | Choice | Rationale / notes |
|---|---|---|
| Language | Go 1.23+ | Static binary, great concurrency story for the WS hub, small image |
| Router | `go-chi/chi/v5` | Idiomatic, stdlib-compatible, zero reflection magic |
| WebSockets | `coder/websocket` | Maintained, minimal, context-aware (phase 2) |
| Database | SQLite via `modernc.org/sqlite` | **Pure Go, no CGO** → trivially static binaries and cross-compilation. WAL mode for concurrent readers |
| Migrations | embedded SQL files, applied on boot | No external tooling; versioned in `internal/store/migrations/` |
| Password hashing | `golang.org/x/crypto/argon2` (argon2id) | Current best practice; parameters stored per-hash |
| Sessions | opaque 256-bit tokens, SHA-256 at rest, httpOnly cookie | No JWT complexity; revocable server-side |
| Frontend framework | Preact 10 + `preact-router` | ~4 KB runtime; component model without React weight |
| Build tooling | Vite 5 + TypeScript | Fast dev server (`make dev` proxies /api), tiny prod bundles |
| Frontend state | `@preact/signals` | Fine-grained updates; no state library bloat |
| Game rendering | DOM + CSS for boards/cards; SVG for chess/checkers pieces | No canvas engine needed for turn-based games |
| Tests | Go `testing`, `httptest`; Vitest; Playwright (e2e, phase 1+) | Table-driven tests for game rules |
| Lint | `staticcheck`, `gofmt`; `eslint` + `prettier` for web | CI gates |
| Container base | `gcr.io/distroless/static-debian12:nonroot` | ~2 MB base; includes CA certs and tzdata; no shell |

Rejected alternatives (documented for posterity):

- **Node/TS backend** — fine choice, but larger images/RAM and a runtime to
  patch on a self-hosted box.
- **Postgres** — superior under heavy concurrent writes, but Puzzy's write
  volume (a result insert per finished game, occasional moves) is far below
  SQLite's comfort zone. Revisit only if phase-3 matchmaking load demands it.
- **mattn/go-sqlite3** — CGO requirement breaks easy static builds.
- **React/Next** — SSR and bundle weight buy nothing for a game SPA on a LAN
  or small VPS.

---

## 4. Game engine design

### 4.1 Principles

1. **A game is a module, not a fork.** `internal/games/<slug>` (server rules,
   seeds, validation) + `web/src/games/<slug>` (UI + local logic). The registry
   discovers games via an init-time `Register()` call.
2. **The server owns secrets and seeds.** Clients receive a seed or challenge
   descriptor, never the answer.
3. **Validation happens server-side, always.** Two mechanisms (below): secret
   comparison and deterministic replay.
4. **Multiplayer is authoritative.** Phase 2 games never trust client state;
   clients send intents ("move e2e4"), the server computes the new state and
   broadcasts it.

### 4.2 Server-side interface

```go
// internal/games/registry.go

type Mode int

const (
    ModeSolo Mode = iota
    ModeMultiplayer
)

type Meta struct {
    Slug        string `json:"slug"`        // "wordle"
    Title       string `json:"title"`
    Description string `json:"description"`
    Mode        Mode   `json:"mode"`
    Daily       bool   `json:"daily"`       // supports daily challenge
}

// SoloGame is implemented by every solo game package.
type SoloGame interface {
    Meta() Meta

    // DailyChallenge returns the descriptor for the UTC (or configured) day:
    // e.g. a numeric seed for solitaire, or an opaque challenge id for wordle.
    // The descriptor must not leak the answer.
    DailyChallenge(day time.Time) (Challenge, error)

    // ValidateResult checks a submitted result against the challenge.
    // Returns the canonical, persisted result (score, won, duration) or an
    // error explaining rejection. Never trusts client-supplied score.
    ValidateResult(ch Challenge, sub Submission) (Result, error)
}

type Challenge struct {
    ID    string    `json:"id"`    // "wordle:2026-09-01"
    Seed  uint64    `json:"seed"` // 0 when not seed-based
    Expires time.Time `json:"expires"`
}

type Submission struct {
    ChallengeID string        `json:"challengeId"`
    Moves       []json.RawMessage `json:"moves"` // full move log for replay
    DurationMS  int64         `json:"durationMs"`
}

type Result struct {
    Won       bool   `json:"won"`
    Score     int64  `json:"score"`
    Detail    json.RawMessage `json:"detail,omitempty"` // e.g. guess pattern list
}
```

Multiplayer games (phase 2) implement a separate interface consumed by the hub:

```go
// internal/hub (phase 2)

type MultiplayerGame interface {
    Meta() Meta
    NewMatch(players []store.User) (InitialState, error)
    // ApplyMove validates a move against current state, returns next state
    // plus per-player visibility (e.g. whose turn it is).
    ApplyMove(state State, playerID int64, move json.RawMessage) (State, error)
    // LegalMoves is optional; used to hint the UI and double-check clients.
}
```

Chess/checkers rules live in `internal/games/chess` / `checkers` as pure
functions over a state struct — reusable by the hub, by tests, and (via a
generated TS mirror) optionally by the frontend for move highlighting. The
TS mirror is **advisory only**; the server's Go implementation is the referee.

### 4.3 Anti-cheat: two validation mechanisms

**Secret comparison (wordle).** The word of the day never leaves the server.
The client sends each guess to `POST /api/games/wordle/guess`; the server
returns the green/yellow/gray pattern and increments a per-user guess counter.
The final result is derived entirely server-side, so there is nothing to
falsify client-side. Free-play wordle (random words) uses the replay method.

**Deterministic replay (solitaire, word search, and free-play variants).**
The server generates the challenge from a seed it issued. On result
submission, the client sends its **complete move log**; the server
re-simulates the game from the same seed and rejects any log that contains an
illegal move, an impossible win, or a duration below a human-plausibility
floor (per-game, e.g. solitaire < 10 s ⇒ reject and flag). Replays are
idempotent-keyed by `(user_id, challenge_id)` to prevent double-submission.

> The client's local RNG is irrelevant to validation: the server re-derives
> the puzzle from the seed in Go. The browser's seeded PRNG (`web/src/lib/rng.ts`,
> mulberry32) exists only so the UI can render the same deal the server will
> later verify.

### 4.4 Adding a new solo game (checklist)

1. `internal/games/<slug>/` — implement `SoloGame`; add word banks / generators;
   table-driven tests for rules and replay validation.
2. `web/src/games/<slug>/` — UI component, local logic using the shared seeded
   PRNG, move-log recorder (every user action appended, that log is the
   submission payload).
3. `internal/games/<slug>/register.go` — call `registry.Register(...)` in `init()`.
4. If the game has a word bank, add it to `internal/games/<slug>/bank.txt`
   (embedded via `go:embed`) or a `word_bank` table load script.
5. Add a `Meta` entry (title, description, icon) — the home screen and
   `GET /api/games` render from the registry. No other core edits.

---

## 5. Data model

SQLite, WAL mode, `foreign_keys=ON`. All timestamps UTC (stored as RFC 3339
text or unix integer; the spec uses `TEXT` ISO-8601 for readability).

```sql
-- internal/store/migrations/001_init.sql

CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT    NOT NULL,            -- argon2id, PHC string
    is_admin      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,               -- sha256(token)
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT    NOT NULL,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_sessions_user ON sessions(user_id);

CREATE TABLE game_results (
    id           INTEGER PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users(id),
    game_slug    TEXT    NOT NULL,
    challenge_id TEXT    NOT NULL,             -- "wordle:2026-09-01", "solitaire:seed:17"
    won          INTEGER NOT NULL,
    score        INTEGER NOT NULL,
    duration_ms  INTEGER NOT NULL,
    detail       TEXT,                         -- JSON (patterns, move count, …)
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    UNIQUE (user_id, game_slug, challenge_id)  -- idempotent submissions
);
CREATE INDEX idx_results_board ON game_results(game_slug, challenge_id, score);
CREATE INDEX idx_results_user ON game_results(user_id, game_slug, created_at);

CREATE TABLE word_bank (
    word       TEXT PRIMARY KEY,
    length     INTEGER NOT NULL,
    difficulty INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_bank_length ON word_bank(length, difficulty);

-- phase 2 ---------------------------------------------------------------

CREATE TABLE matches (
    id         INTEGER PRIMARY KEY,
    game_slug  TEXT    NOT NULL,
    status     TEXT    NOT NULL DEFAULT 'open',  -- open|active|finished|aborted
    state_json TEXT,                             -- latest authoritative state
    winner_id  INTEGER REFERENCES users(id),
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    finished_at TEXT
);

CREATE TABLE match_players (
    match_id  INTEGER NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users(id),
    seat      INTEGER NOT NULL,                 -- 0|1
    rating    INTEGER NOT NULL DEFAULT 1200,    -- phase 3: ELO snapshot
    PRIMARY KEY (match_id, user_id)
);

CREATE TABLE moves (
    id        INTEGER PRIMARY KEY,
    match_id  INTEGER NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    seq       INTEGER NOT NULL,                 -- 0,1,2,…
    user_id   INTEGER NOT NULL,
    payload   TEXT    NOT NULL,                 -- JSON move intent
    created_at TEXT   NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    UNIQUE (match_id, seq)
);
```

Notes:

- `game_results` UNIQUE key gives free idempotency and one-attempt-per-day
  enforcement for dailies (a retry overwrites via `INSERT OR REPLACE` policy
  decided per game — wordle dailies are strictly one attempt).
- Word lists are loaded from embedded `.txt` files into `word_bank` on first
  boot, then upgraded by later migrations.
- Rating/ELO columns exist from phase 2 so phase 3 doesn't need a migration
  of this table's primary key shape.

---

## 6. API specification

Base: `/api`. All responses `{ "ok": true, ... }` or
`{ "ok": false, "error": { "code": "...", "msg": "..." } }`.
Auth via `puzzy_session` httpOnly cookie. CSRF: all mutating endpoints are
same-origin-enforced (check `Origin`/`Referer` when a session cookie is
present) plus `X-Puzzy-CSRF` header mirrored from a non-httpOnly token cookie
for defense in depth.

### 6.1 Auth & profile

| Method | Path | Auth | Body / notes |
|---|---|---|---|
| POST | `/api/auth/register` | — | `{username, password}` → sets session; validates username `^[a-zA-Z0-9_]{3,20}$`, password ≥ 8 chars. 429 if registration closed/rate-limited |
| POST | `/api/auth/login` | — | `{username, password}` → session cookie (30 d sliding) |
| POST | `/api/auth/logout` | ✓ | clears session server-side |
| GET | `/api/me` | ✓ | `{id, username, is_admin, created_at}` |

### 6.2 Games & challenges

| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/api/games` | — | catalog from the registry: `[{slug,title,description,mode,daily}]` |
| GET | `/api/games/:slug/daily` | — | today's `Challenge` (id, seed, expires). 404 if the game has no daily mode |
| GET | `/api/games/:slug/challenge` | — | practice mode: fresh random `Challenge` (random seed, not daily-unique) |
| POST | `/api/games/wordle/guess` | ✓ | `{challengeId, guess}` → `{pattern: [0\|1\|2;5], guessIndex, done, won}`. Rate-limited. Word of the day never returned |
| POST | `/api/games/:slug/results` | ✓ | `Submission` → validated `Result` + updated stats. Idempotent per (user, challenge) |

### 6.3 Stats & social

| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/api/stats/:slug` | ✓ | personal: games played, win rate, current streak, best streak, last 30 results |
| GET | `/api/stats` | ✓ | all games summary for the profile screen |
| GET | `/api/leaderboards/:slug?scope=daily\|week\|all` | — | top 50; daily scope requires `challengeId` |

### 6.4 WebSocket protocol (phase 2)

Endpoint `GET /ws` (upgrade with session cookie). One connection per user;
JSON envelopes both ways:

```jsonc
// client → server
{ "type": "lobby.subscribe" }
{ "type": "match.create", "game": "chess", "invite": "alice" }   // or open challenge
{ "type": "match.join", "matchId": 42 }
{ "type": "move", "matchId": 42, "payload": { "from": "e2", "to": "e4" } }
{ "type": "resign", "matchId": 42 }

// server → client
{ "type": "lobby.state", "matches": [ { "id": 42, "game": "chess", "players": ["bob", null] } ] }
{ "type": "match.state", "matchId": 42, "state": { /* authoritative, seat-aware */ } }
{ "type": "match.over", "matchId": 42, "winner": "alice", "reason": "checkmate" }
{ "type": "ping" }  // client must reply { "type": "pong" } within 30 s
```

Server behavior: hub goroutine per match; moves serialized by seq; illegal
moves rejected with `{ "type": "error", ... }` and state unchanged; state
snapshots are persisted to `matches.state_json` after every accepted move so
a server restart (or opponent reconnect) resumes cleanly. Turn timers are
optional per match creation (`{ "clock": 300 }` seconds/move or none).

---

## 7. Security

- **Passwords:** argon2id (64 MB, t=1, p=4 — tuned for a small VPS), PHC
  string stored; constant-time comparison. Username enumeration resisted via
  uniform "invalid credentials" errors.
- **Sessions:** 256-bit random tokens; SHA-256 hash at rest; httpOnly,
  Secure, SameSite=Lax cookie; 30-day expiry, sliding renewal; logout and
  "logout everywhere" revoke rows.
- **Transport:** TLS terminated by Caddy (compose) or any reverse proxy; the
  binary itself listens on plain HTTP on localhost/a private interface.
  HSTS set at the proxy.
- **Headers:** `Content-Security-Policy: default-src 'self'`, no inline
  scripts (Vite emits hashed files), `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: same-origin`.
- **Rate limits (in-memory token bucket, per IP + per user):** register 5/h,
  login 10/15 min, wordle guesses 60/5 min, result submission 20/5 min.
- **Input validation:** all request bodies JSON-decoded with strict limits
  (max 32 KB); move logs capped per game (e.g. ≤ 1000 moves).
- **Anti-abuse of dailies:** results keyed `(user, game, challenge_id)`; the
  daily `challenge_id` is date-derived server-side so clients can't mint
  practice challenges that count as dailies.
- **Container hardening:** runs as UID 65532 (distroless nonroot), read-only
  root filesystem, only `/data` writable, `no-new-privileges`.
- **Disclosure posture:** it's a multi-user self-hosted box — spec assumes
  players are semi-trusted; the anti-cheat above is about fairness and
  accidental client bugs, not adversarial reverse-engineering of a native app.
  Server secrets (session signing not needed — opaque tokens; word list)
  never ship to the client bundle.

---

## 8. Deployment & operations

### 8.1 Build

Multi-stage `Dockerfile`:

```dockerfile
# 1 — frontend
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build          # → /src/web/dist

# 2 — binary (pure Go: CGO_ENABLED=0)
FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ internal/
COPY --from=web /src/web/dist internal/httpx/dist   # matched by go:embed
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/puzzy ./cmd/puzzy

# 3 — runtime
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/puzzy /puzzy
VOLUME /data
ENV PUZZY_DB_PATH=/data/puzzy.db
EXPOSE 8080
USER 65532
ENTRYPOINT ["/puzzy"]
```

### 8.2 Configuration (env)

| Var | Default | Purpose |
|---|---|---|
| `PUZZY_ADDR` | `:8080` | listen address |
| `PUZZY_DB_PATH` | `./puzzy.db` | SQLite file |
| `PUZZY_REGISTRATION` | `open` | `open` / `closed` (invite-only via admin) |
| `PUZZY_DAILY_TZ` | `UTC` | IANA zone; day boundary for dailies |
| `PUZZY_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / structured JSON |
| `PUZZY_RATE_LIMIT` | `on` | disable behind a trusted proxy's own limits |

### 8.3 Run

```bash
# bare docker
docker run -d --name puzzy -p 127.0.0.1:8080:8080 \
  -v puzzy-data:/data --read-only --security-opt no-new-privileges \
  --restart unless-stopped ghcr.io/<you>/puzzy:latest
```

`docker-compose.yml` (app + Caddy with automatic TLS):

```yaml
services:
  puzzy:
    image: ghcr.io/<you>/puzzy:latest
    volumes: [ "puzzy-data:/data" ]
    read_only: true
    security_opt: [ "no-new-privileges" ]
    restart: unless-stopped
    networks: [ internal ]
  caddy:
    image: caddy:2-alpine
    ports: [ "80:80", "443:443" ]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - caddy-data:/data
    restart: unless-stopped
    networks: [ internal ]
volumes: { puzzy-data: {}, caddy-data: {} }
networks: { internal: {} }
```

`Caddyfile`: `puzzle.example.com { reverse_proxy puzzy:8080 }`

### 8.4 Operational care

- **Backups:** SQLite in WAL mode — back up with
  `sqlite3 /data/puzzy.db ".backup /data/backup.db"` on a cron (hot-copying
  the file alone can miss WAL contents). Optional: Litestream for continuous
  replication to S3/another box; the binary needs no changes for either.
- **Upgrades:** pull image, restart; migrations run on boot inside a
  transaction; a 1-minute downtime for a friends-and-family server is fine.
- **Health:** `GET /api/health` returns `{ok, uptime, db_ok, users, games}` —
  wire to uptime-kuma or similar.
- **Logging:** structured JSON to stdout (docker logs); request logs at
  `info`, WS frames at `debug` only.
- **Resource budget (acceptance):** image ≤ 25 MB; idle RSS ≤ 64 MB; 50
  concurrent solo players + 10 live matches ≤ 128 MB RSS, p99 REST < 50 ms
  on a 1-vCPU VPS.
- **Observability of fairness:** rejected validations logged with reason
  codes (not user-facing) so the operator can spot a broken client build vs.
  a cheater.

---

## 9. Testing strategy

| Layer | Tooling | What is covered |
|---|---|---|
| Game rules (Go) | `go test` table-driven | every rule branch: wordle pattern edges (duplicate letters), solitaire move legality, word search adjacency, (phase 2) chess/checkers perft counts |
| Replay validation | `go test` | generated move logs: legal win accepted; mutated illegal move, impossible win, sub-floor duration, oversized log all rejected |
| HTTP handlers | `httptest` | auth flows, idempotent submissions, rate limits, challenge-scoping (practice ≠ daily) |
| Store | `go test` on temp DBs | migrations apply cleanly from scratch **and** from prior versions |
| Frontend units | Vitest | seeded PRNG determinism, move-log recorder, reducers |
| E2E | Playwright (smoke) | register → play a full wordle daily → see stats; chess match between two contexts (phase 2) |
| Load | `vegeta` / `k6` script in `tools/` | the 8.4 budget, run before each release |

CI (GitHub Actions): `gofmt` + `go vet` + `staticcheck`, `go test -race ./...`,
web `eslint` + `vitest`, Docker build, image-size check ≤ 25 MB (fail the
build if exceeded).

---

## 10. Roadmap

**Phase 0 — Skeleton (1–2 weeks of evenings)**
Repo layout, config, store + migrations, auth (register/login/logout/me),
embedded SPA shell with routing and login screens, Dockerfile + compose,
CI green end-to-end, `/api/health`.

**Phase 1 — Solo MVP (2–3 weeks)**
Game registry + `SoloGame` interface; wordle daily (server-side guess
endpoint, word bank, stats, streaks, daily leaderboard); solitaire with
seeded deals + replay validation; word search with seeded grids; stats
screens; load-test budget verified.

**Phase 2 — Multiplayer turn-based (3–4 weeks)**
`coder/websocket` hub, lobby, match lifecycle + persistence, chess and
checkers with Go rules engines, invite links (`/#/join/<matchId>`), reconnect
via state snapshots, match history.

**Phase 3 — Polish & depth**
ELO ratings + matchmaking queue, friends list, spectators, turn clocks,
sudoku/2048/minesweeper, PWA install/offline shell, admin endpoints
(kick match, close registration), optional Litestream doc.

**Future ideas (explicitly out of current scope)**
Community game plugins behind a manifest + sandbox; team word games; per-
instance custom word lists via admin UI; tournament brackets.

---

## Appendix A — Error codes

| Code | HTTP | Meaning |
|---|---|---|
| `bad_request` | 400 | malformed body/params |
| `unauthorized` | 401 | no/invalid session |
| `forbidden` | 403 | not your resource |
| `not_found` | 404 | unknown game/slug/resource |
| `conflict` | 409 | duplicate submission, username taken |
| `rate_limited` | 429 | bucket exhausted (includes `retryAfter`) |
| `invalid_result` | 422 | submission failed validation (fairness) |

## Appendix B — Glossary

- **Challenge** — a server-issued instance of a game: identity + seed/secret
  reference + expiry. Daily challenges are date-derived; practice challenges
  are random.
- **Replay validation** — re-simulating a submitted move log from the seed to
  prove the result.
- **Hub** — phase 2 component owning live match goroutines and fan-out of
  authoritative state.
- **Registry** — in-process catalog of games wired at init time.

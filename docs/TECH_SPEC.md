# Puzzy — Technical Specification

**Version:** 2.0
**Date:** 2026-09-21
**Supersedes:** v1.0 (2026-09-01) — v1 treated "single node, no horizontal scaling" as a permanent non-goal. v2 keeps that simplicity for the first two phases but makes multi-node scale-out a first-class, deliberate later phase: load balancer, replicated app containers, a real database server, autoscaling on K3s, and a traffic-simulation lab.

---

## 1. Overview

Puzzy is a self-hosted web platform for small games and puzzles — wordle, word
search, sudoku, chess, checkers. It is built in two arcs:

1. **The product arc (phases 1–2):** a working platform — one Go binary, one
   SQLite file, a Preact SPA, five playable games, accounts, stats, and
   leaderboards. Deployable anywhere with `docker run`.
2. **The learning arc (phases 3–4):** a self-built lab for distributed-systems
   concepts — replicate the app behind a load balancer, watch shared state
   break, migrate the database, then run autoscaling experiments against real
   and simulated traffic, guided by metrics.

The order matters: you cannot meaningfully load-balance or autoscale an
application that doesn't exist, and every scaling decision gets validated
against observed behavior rather than guesswork.

### 1.1 Goals

- **Working platform first.** All five games playable, solo and (for board
  games) turn-based multiplayer, before any infrastructure work.
- **Pluggable games.** A game is a module (frontend bundle + small Go
  package behind a registry). Adding one touches no core code.
- **Server-verified fairness.** Daily challenge secrets live server-side;
  scored outcomes are validated server-side.
- **Scale-out by evolution, not by pre-building.** The phase-1 monolith is
  designed with four cheap "seams" (§3) so phase 3 is a driver swap and a
  compose file — not a rewrite.
- **The lab is a first-class deliverable.** Load profiles, a bot farm,
  Grafana dashboards, an experiment runbook — these are features of the
  project, not extras.

### 1.2 Non-goals

- Real-time action games (twitch gameplay, physics). Turn-based only.
- Native mobile apps. Responsive web / installable PWA.
- Email flows, OAuth, password recovery email. Username + password.
- Microservices, message queues, Kafka/NATS. One Go binary throughout.
- Redis — unless a concrete cross-node requirement beats sticky sessions
  (§10.4). We start without it on purpose.
- A production HA system. The lab may run a single Postgres and a
  single-node k3s; the point is understanding, not five-nines uptime.

### 1.3 Target games

| Game | Mode | Milestone | Notes |
|---|---|---|---|
| Wordle (daily) | Solo | 1a | Server-held word of the day, streaks |
| Word search | Solo | 1b | Seeded grids from a word bank, replay-validated |
| Sudoku | Solo | 1b | Seeded puzzles, solution-validated |
| Chess | Multiplayer (turn-based) | 1c | Server-authoritative over WebSocket |
| Checkers | Multiplayer (turn-based) | 1c | Same MP infrastructure |
| Solitaire, 2048, minesweeper | Solo | future | Same engine pattern |

---

## 2. Architecture

### 2.1 Phase 1 — the monolith we actually build

```
                    ┌──────────────────────────────────────────────┐
                    │                 Browser                      │
                    │  Preact SPA (game UIs, stats, auth screens)  │
                    │  Local game logic for solo play              │
                    └───────────┬──────────────────────┬───────────┘
                                │ HTTP (static + REST)  │ WS (chess/checkers)
┌───────────────────────────────▼──────────────────────▼───────────┐
│                     puzzy (Go static binary)                     │
│  ┌────────────┐  ┌──────────────┐  ┌───────────────────────────┐ │
│  │ /          │  │ /api/*       │  │ /ws                       │ │
│  │ embedded   │  │ chi router   │  │ hub: lobby, matches,      │ │
│  │ SPA        │  │ auth, games, │  │ server-authoritative move │ │
│  │ (go:embed) │  │ stats, daily │  │ validation, persistence  │ │
│  └────────────┘  └──────┬───────┘  └─────────────┬─────────────┘ │
│  ┌──────────────────────▼────────────────────────▼─────────────┐ │
│  │ store: SQLite (WAL) — users, sessions, results, matches     │ │
│  │ games: registry — per-game packages (rules, seeds, validate)│ │
│  └─────────────────────────────────────────────────────────────┘ │
│  /metrics (Prometheus) · /api/health · pprof (localhost, opt-in) │
└──────────────────────────────┬───────────────────────────────────┘
                               │ single volume
                     ┌─────────▼─────────┐
                     │  /data/puzzy.db   │
                     │  (SQLite + WAL)   │
                     └───────────────────┘
```

Key property: **the browser renders, the server is the source of truth.**
Solo games run logic locally for snappy UX, but every scored outcome is
re-derived or bounds-checked by the server. Multiplayer games never trust
client state — clients send intents (`e2e4`), the hub computes and
broadcasts authoritative state, and that state is persisted after every
move.

### 2.2 Phase 3 — what the monolith becomes

```
                          ┌─────────┐
                          │ Traefik │  LB: HTTP round-robin;
                          │  (LB)   │  /ws sticky (cookie)
                          └────┬────┘
        ┌──────────────────────┼──────────────────────┐
        │                      │                      │
   ┌────▼────┐            ┌────▼────┐            ┌────▼────┐
   │ puzzy 1 │            │ puzzy 2 │            │ puzzy N │   stateless
   │  app    │            │  app    │            │  app    │   (seams §3)
   └────┬────┘            └────┬────┘            └────┬────┘
        └──────────────────────┼──────────────────────┘
                        ┌──────▼──────┐   ┌──────────────┐
                        │  PostgreSQL │   │ Prometheus + │
                        │ (the writer │   │   Grafana    │
                        │  of record) │   │  (scrape all)│
                        └─────────────┘   └──────────────┘
```

No component on the left changes its code. The apps become stateless because
the §3 seams already put every piece of shared state in the database and every
observation point on `/metrics`.

### 2.3 Repository layout

```
puzzy/
├── cmd/
│   ├── puzzy/main.go          # platform: config, store, router, hub, serve
│   └── botfarm/main.go        # load-lab bot client (phase 3) — same module
├── internal/
│   ├── config/                # env parsing, defaults
│   ├── api/                   # chi routes, handlers, middleware
│   ├── auth/                  # argon2id hashing, session issue/verify
│   ├── store/                 # ALL SQL lives here (the seam)
│   │   └── migrations/        # 001_init.sql, … (dialect: sqlite now, +pg later)
│   ├── games/                 # registry + shared game interfaces
│   │   ├── registry.go
│   │   ├── wordle/            # word bank, daily pick, guess evaluation
│   │   ├── wordsearch/        # seeded grid generation, validation
│   │   ├── sudoku/            # seeded puzzle generation, solution check
│   │   ├── chess/             # pure rules engine (used by hub + tests)
│   │   └── checkers/
│   ├── hub/                   # WS lobby, match lifecycle, per-move persistence
│   └── httpx/                 # writeJSON, error envelope, embedded SPA, metrics
├── web/                       # Preact + Vite + TypeScript
│   ├── src/
│   │   ├── lib/               # api client, seeded PRNG, shared UI
│   │   ├── screens/           # home, profile, leaderboards, login
│   │   └── games/             # wordle/, wordsearch/, sudoku/, chess/, checkers/
│   └── dist/                  # build output; synced into internal/httpx/dist
│                              # by Makefile/Dockerfile (go:embed cannot
│                              # traverse parent dirs), then embedded by httpx
├── deploy/
│   ├── compose/               # phase 2: app+prometheus+grafana; phase 3: +LB,+pg
│   └── k3s/                   # phase 4: manifests, HPA, prometheus-adapter rules
├── tools/load/                # k6 scenarios: browse.js, play.js, match.js
├── docs/TECH_SPEC.md
├── Dockerfile                 # multi-stage; targets: app, botfarm
├── Makefile                   # dev, build, test, lint, load, seed-lab
└── .github/workflows/ci.yml
```

---

## 3. Scale-out seams (the contract that makes phase 3 cheap)

These four choices cost almost nothing in phase 1 and are precisely what a
multi-replica deployment needs. Every one of them is a rule to keep, not a
one-time setup:

| # | Seam | Rule | Cost now | What it buys at phase 3 |
|---|---|---|---|---|
| 1 | **DB-backed sessions** | Session tokens live in the `sessions` table; never in a process map | ~0 | Any replica can authenticate any request; no sticky requirement for HTTP |
| 2 | **All SQL in `internal/store`** | Handlers and the hub call store methods; no SQL elsewhere, no repository-interface layer (that would be ceremony) | ~0 | Postgres becomes a driver swap inside one package |
| 3 | **Metrics from day one** | `/metrics` on every binary from the first commit; every route, WS message, and DB query is instrumented (§8) | ~1 day | The LB, the autoscaler, and you all read the same truth |
| 4 | **Per-move match persistence** | The hub writes the authoritative match state to `matches.state_json` after **every** accepted move; in-memory hub state is a cache, never the record | small write per move | Node crashes, reconnects, and multi-node routing all recover from the DB |

What we deliberately **defer**, with the reason we'll know it's time:

- **Redis** — only if a cross-node requirement appears that sticky sessions
  can't satisfy (e.g. spectator broadcast across nodes). Turn-based games
  don't have that requirement.
- **Message queue / job framework** — the platform's background work (daily
  word generation, stats rollups) fits in a goroutine with a `time.Ticker`.
  The bot farm (§11.2) is the worker pattern in this project, and it exists
  for a real reason: generating load.
- **Kubernetes (full)** — k3s gives us HPA and the standard objects at a
  weight a VPS can carry.

---

## 4. Tech stack & rationale

| Layer | Choice | Rationale / notes |
|---|---|---|
| Language | Go 1.25+ | Static binary, first-class concurrency for the WS hub, small images, and the load-tooling ecosystem (k6, vegeta, Prometheus) is Go-native |
| Router | `go-chi/chi/v5` | Idiomatic, stdlib-compatible, no reflection magic |
| WebSockets | `coder/websocket` | Maintained, minimal, context-aware |
| Database (phases 1–2) | SQLite via `modernc.org/sqlite` | **Pure Go, no CGO** → static builds and cross-compilation stay trivial. WAL mode for concurrent readers |
| Database (phase 3+) | PostgreSQL 16 via `jackc/pgx` (stdlib mode) | The writer of record once replicas exist; pgx stdlib keeps `store` on `database/sql` |
| Migrations | Embedded numbered SQL files, applied on boot | No external tooling; `migrations/sqlite/` now, `migrations/postgres/` added at phase 3 |
| Password hashing | `golang.org/x/crypto/argon2` (argon2id) | Current best practice; parameters stored per-hash. Note: intentionally CPU/memory-heavy — see experiment 6 (§11.3) |
| Sessions | Opaque 256-bit tokens, SHA-256 at rest, httpOnly cookie | Revocable server-side; works on every replica (seam 1) |
| Metrics | `prometheus/client_golang` | Standard exposition format; k3s/Prometheus ecosystem reads it natively |
| Frontend | Preact 10 + `preact-router` + `@preact/signals` | ~4 KB runtime; games need client interactivity (boards, keyboards, drag targets), which is where server-rendered approaches get awkward |
| Game rendering | DOM + CSS for grids/cards; SVG pieces for chess/checkers | No canvas engine needed for turn-based games |
| Tests | Go `testing`/`httptest`; Vitest; Playwright (e2e); k6 + bot farm (load) | See §12 |
| Lint | `staticcheck`, `gofmt`; `eslint`/`prettier` | CI gates |
| Load tools | k6 (scripted HTTP+WS scenarios), vegeta (quick saturation), bot farm (realistic play) | §11 |
| Container base | `gcr.io/distroless/static-debian12:nonroot` | ~2 MB base; CA certs + tzdata; no shell |
| LB (phase 3 compose) | Traefik v3 | Dynamic backend discovery via labels — `docker compose up --scale app=3` just works; sticky cookie per router; built-in metrics. nginx needs upstream regeneration when replicas change; HAProxy is fine but less label-driven |
| Orchestrator (phase 4) | k3s + HPA (`autoscaling/v2`) | Industry-standard objects at single-binary weight; ships metrics-server, Traefik ingress, local-path storage |

Rejected / deferred alternatives:

- **Postgres from day one** — nothing in phases 1–2 needs it; carrying a
  second service before replicas exist adds ops to the phase where the goal
  is shipping games. The migration (experiment 3) is worth more as an
  exercise than as a day-one decision.
- **Node/Elixir backend** — both viable; Go wins on single-binary deployment
  and the load-tooling story for this particular lab.
- **`mattn/go-sqlite3`** — CGO breaks easy static builds.
- **React/Next** — SSR and bundle weight buy nothing for a game SPA.
- **Redis pub/sub backplane** — the correct answer to cross-node WS *if*
  stickiness is insufficient; we choose stickiness first and keep the
  per-move persistence that makes a later backplane possible.

---

## 5. Game engine design

### 5.1 Principles

1. **A game is a module, not a fork.** `internal/games/<slug>` (rules, seeds,
   validation) + `web/src/games/<slug>` (UI + local logic). The registry
   discovers games via an init-time `Register()` call.
2. **The server owns secrets and seeds.** Clients receive a seed or challenge
   descriptor, never the answer.
3. **Validation happens server-side, always** — via secret comparison or
   deterministic replay (below).
4. **Multiplayer is authoritative.** Clients send intents; the hub computes
   state, persists it (seam 4), and broadcasts it.

### 5.2 Server-side interfaces

```go
// internal/games/registry.go

type Mode int

const (
    ModeSolo Mode = iota
    ModeMultiplayer
)

type Meta struct {
    Slug        string `json:"slug"`
    Title       string `json:"title"`
    Description string `json:"description"`
    Mode        Mode   `json:"mode"`
    Daily       bool   `json:"daily"`
}

// SoloGame is implemented by wordle, wordsearch, sudoku.
type SoloGame interface {
    Meta() Meta

    // DailyChallenge returns the descriptor for the configured day:
    // an opaque id ("wordle:2026-09-21") and/or a numeric seed
    // (wordsearch/sudoku). Must not leak the answer.
    DailyChallenge(day time.Time) (Challenge, error)

    // ValidateResult checks a submission against the challenge and
    // returns the canonical persisted result. Never trusts a
    // client-supplied score.
    ValidateResult(ch Challenge, sub Submission) (Result, error)
}

type Challenge struct {
    ID      string    `json:"id"`  // "wordle:2026-09-21", "sudoku:seed:17"
    Seed    uint64    `json:"seed"`
    Expires time.Time `json:"expires"`
}

type Submission struct {
    ChallengeID string          `json:"challengeId"`
    Moves       []json.RawMessage `json:"moves"` // move log for replay games
    DurationMS  int64           `json:"durationMs"`
}

type Result struct {
    Won    bool            `json:"won"`
    Score  int64           `json:"score"`
    Detail json.RawMessage `json:"detail,omitempty"`
}
```

Multiplayer games implement a separate interface consumed by the hub:

```go
// internal/hub

type MultiplayerGame interface {
    Meta() Meta
    NewMatch(players []store.User) (State, error)
    // ApplyMove validates intent against current state, returns next state.
    ApplyMove(state State, seat int, move json.RawMessage) (State, error)
}
```

Chess/checkers rules are pure functions over a state struct — reusable by the
hub and by tests. The frontend may embed a TypeScript mirror for move
highlighting; the mirror is advisory only, the Go engine is the referee.

### 5.3 Anti-cheat: two validation mechanisms

**Secret comparison (daily wordle).** The word of the day never leaves the
server. Each guess goes to `POST /api/games/wordle/guess`; the server returns
the green/yellow/gray pattern and tracks the guess count. The final result is
derived entirely server-side — there is nothing to falsify client-side.

**Deterministic replay (word search, sudoku, practice variants).** The server
generates the puzzle from a seed it issued. On submission the client sends its
complete move log; the server re-derives the puzzle from the same seed in Go
and rejects any log containing an illegal move, an impossible win, or a
duration below a human-plausibility floor per game. The client's local RNG
(`web/src/lib/rng.ts`, mulberry32) exists only to render the same puzzle the
server will verify.

**Daily wordle resume.** In-progress guess state is persisted as JSON in
`game_results.detail` (status `in_progress` → `won`/`lost`), keyed by
`(user, game, challenge)`. A restart or page reload resumes the attempt —
and because the state is in the DB (not the process), it survives replica
failover too.

### 5.4 Adding a new solo game (checklist)

1. `internal/games/<slug>/` — implement `SoloGame`; generators/banks;
   table-driven tests for rules and replay validation.
2. `web/src/games/<slug>/` — UI, local logic using the shared seeded PRNG,
   move-log recorder (every user action appended — the log *is* the
   submission payload).
3. `register.go` in the package calls `registry.Register(...)` in `init()`.
4. Word lists / puzzle banks embedded via `go:embed` where static.
5. Add `Meta` — the home screen and `GET /api/games` render from the
   registry. No other core edits.

---

## 6. Data model

SQLite (phases 1–2), WAL mode, `foreign_keys=ON`. Timestamps UTC as ISO-8601
`TEXT`. Phase 3 re-expresses this schema in the Postgres dialect
(`INTEGER PRIMARY KEY` → `BIGSERIAL`, `strftime` → `now()`, etc.) in
`migrations/postgres/`; the tables and their semantics are identical.

```sql
-- migrations/sqlite/001_init.sql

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
    challenge_id TEXT    NOT NULL,             -- "wordle:2026-09-21"
    won          INTEGER NOT NULL,
    score        INTEGER NOT NULL,             -- wordle: guesses used; lower = better
    duration_ms  INTEGER NOT NULL,
    detail       TEXT,                         -- JSON: patterns, in-progress state, …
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

-- multiplayer (milestone 1c; tables ship in 001 so phase 3 needs no reshape) --

CREATE TABLE matches (
    id         INTEGER PRIMARY KEY,
    game_slug  TEXT    NOT NULL,
    status     TEXT    NOT NULL DEFAULT 'open',  -- open|active|finished|aborted
    state_json TEXT,                             -- authoritative, per-move snapshot
    winner_id  INTEGER REFERENCES users(id),
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    finished_at TEXT
);

CREATE TABLE match_players (
    match_id  INTEGER NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    user_id   INTEGER NOT NULL REFERENCES users(id),
    seat      INTEGER NOT NULL,                 -- 0|1
    rating    INTEGER NOT NULL DEFAULT 1200,    -- phase 4+: ELO snapshot
    PRIMARY KEY (match_id, user_id)
);

CREATE TABLE moves (
    id        INTEGER PRIMARY KEY,
    match_id  INTEGER NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
    seq       INTEGER NOT NULL,
    user_id   INTEGER NOT NULL,
    payload   TEXT    NOT NULL,                 -- JSON move intent
    created_at TEXT   NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    UNIQUE (match_id, seq)
);
```

Notes:

- `game_results` UNIQUE key = free idempotency and one-attempt-per-day for
  dailies.
- Bots are ordinary users (`bot_<random>` usernames); no schema change.
- `matches.state_json` after **every** move is seam 4 made concrete.

---

## 7. API specification

Base: `/api`. Responses: `{ "ok": true, ... }` or
`{ "ok": false, "error": { "code": "...", "msg": "..." } }`. Auth via the
`puzzy_session` httpOnly cookie. Mutating endpoints check `Origin`/`Referer`
(CSRF defense) plus a mirrored CSRF token cookie.

| Method | Path | Auth | Notes |
|---|---|---|---|
| POST | `/api/auth/register` | — | `{username, password}`; username `^[a-zA-Z0-9_]{3,20}$`, pw ≥ 8; 429 when closed/throttled |
| POST | `/api/auth/login` | — | sets 30-day sliding session |
| POST | `/api/auth/logout` | ✓ | revokes server-side |
| GET | `/api/me` | ✓ | `{id, username, is_admin}` |
| GET | `/api/games` | — | catalog from the registry |
| GET | `/api/games/:slug/daily` | — | today's `Challenge`; 404 if no daily mode |
| GET | `/api/games/:slug/challenge` | — | practice: fresh random-seed `Challenge` |
| POST | `/api/games/wordle/guess` | ✓ | `{challengeId, guess}` → `{pattern, guessIndex, done, won}`; server tracks guesses in `detail`; rate-limited |
| POST | `/api/games/:slug/results` | ✓ | `Submission` → validated `Result`; idempotent per (user, challenge) |
| GET | `/api/stats` | ✓ | all-games summary for profile |
| GET | `/api/stats/:slug` | ✓ | played, win %, streaks, distribution, last 30 |
| GET | `/api/leaderboards/:slug?scope=daily\|week\|all` | — | top 50; daily requires `challengeId`; wordle ordering: won desc, score asc |
| GET | `/api/health` | — | `{ok, uptime, db_ok, version}` — LB health checks + uptime monitors |
| GET | `/metrics` | — | Prometheus exposition (§8); **not** under `/api` so scrapes never share rate limits |

### WebSocket protocol (`/ws`, milestone 1c)

JSON envelopes both ways:

```jsonc
// client → server
{ "type": "lobby.subscribe" }
{ "type": "match.create", "game": "chess", "invite": "alice" }
{ "type": "match.join",   "matchId": 42 }
{ "type": "move",         "matchId": 42, "payload": { "from": "e2", "to": "e4" } }
{ "type": "resign",       "matchId": 42 }

// server → client
{ "type": "lobby.state", "matches": [ /* open matches */ ] }
{ "type": "match.state", "matchId": 42, "state": { /* authoritative, seat-aware */ } }
{ "type": "match.over",  "matchId": 42, "winner": "alice", "reason": "checkmate" }
{ "type": "error",       "msg": "not your turn" }
{ "type": "ping" }   // reply { "type": "pong" } within 30 s or the hub drops the connection
```

Hub behavior: one goroutine per match serializes moves by `seq`; illegal
moves return `error` with state unchanged; state is persisted after every
accepted move, so reconnects and crashes resume cleanly. At phase 3 the LB
pins `/ws` connections to one replica (sticky cookie) — cross-node fan-out
is explicitly out of scope until a requirement demands a backplane (§3).

---

## 8. Observability

**Rule: every binary speaks Prometheus from its first commit** (seam 3).
Scraped by the lab's Prometheus (phase 2+); even in phase 1, `curl :8080/metrics`
after a load run tells you where time went.

### 8.1 Metrics catalog

| Metric | Type | Labels | Why it exists |
|---|---|---|---|
| `http_requests_total` | counter | `method,route,code` | R (rate) + E (errors) of RED |
| `http_request_duration_seconds` | histogram | `method,route` | D (duration); p95 per route on the main Grafana board |
| `ws_connections_active` | gauge | — | connection pressure; later an HPA signal (experiment 7) |
| `ws_messages_total` | counter | `type,direction` | moves/sec, lobby traffic |
| `matches_active` | gauge | `game` | live games per node |
| `game_results_total` | counter | `game,won` | real play throughput |
| `db_query_duration_seconds` | histogram | `query` | logical query name, never raw SQL; spots N+1s and lock waits |
| `db_errors_total` | counter | `query,code` | catches `SQLITE_BUSY` in experiment 2, pool exhaustion at phase 3 |
| `go_*`, `process_*` | — | — | free from the default registry: goroutines, GC, RSS |

Instrumentation lives in `internal/httpx` middleware — route handlers stay
clean, and instrumentation can't be forgotten when a route is added.

### 8.2 Logging

`slog` JSON to stdout. Requests at `info` (method, route, status, duration,
request-id); WS frames at `debug` only. Error logs carry the request-id so a
Grafana spike can be cross-referenced into `docker logs`.

### 8.3 Debug surface

`net/http/pprof` binds `127.0.0.1:6060` when `PUZZY_PPROF=on` — never exposed
through the LB. Used during load experiments (CPU profile while a profile
runs; `go tool pprof` against the collected file).

### 8.4 Dashboards (phase 2, Grafana)

- **RED** — request rate, error rate, p95 by route.
- **Games** — active matches, WS connections, moves/sec, results/sec.
- **Infra** — goroutines, GC pause, RSS, DB p95, `db_errors_total` by code.

---

## 9. Security

- **Passwords:** argon2id (64 MB, t=1, p=4), PHC string stored, constant-time
  verify, uniform "invalid credentials" errors (no username enumeration).
- **Sessions:** 256-bit random tokens, SHA-256 at rest, httpOnly + Secure +
  SameSite=Lax cookie, 30-day sliding, revocable per-device.
- **Transport:** TLS at the proxy (Traefik/k3s ingress); the binary serves
  plain HTTP on a private network. HSTS at the proxy.
- **Headers:** CSP `default-src 'self'`, no inline scripts, `nosniff`,
  `Referrer-Policy: same-origin`.
- **Rate limits:** in-memory token bucket per IP+user — register 5/h, login
  10/15 min, guesses 60/5 min, results 20/5 min. **Known phase-1 limitation,
  accepted deliberately:** with N replicas each node buckets independently, so
  effective limits multiply by N. Fine for the lab; if it ever matters, the
  shared-store version is a contained change behind the same middleware.
- **Lab overrides:** the lab runs against a **seeded, throwaway instance**
  with `PUZZY_REGISTRATION=open`, `PUZZY_RATE_LIMIT=off`. Production keeps
  strict limits. Config difference only — same binary.
- **Input:** strict JSON limits (32 KB), move logs capped per game.
- **Container:** distroless nonroot (UID 65532), read-only rootfs, only
  `/data` writable, `no-new-privileges`.
- **Posture:** players are semi-trusted (it's a friends-and-family instance);
  anti-cheat targets fairness and client bugs, not nation-state adversaries.
  Server secrets never ship in the client bundle.

---

## 10. Deployment & operations

### 10.1 Build

One multi-stage `Dockerfile`, two targets:

```dockerfile
# 1 — frontend
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package*.json ./
RUN npm ci
COPY web/ ./
RUN npm run build                       # → web/dist

# 2 — binaries (pure Go)
FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ internal/
COPY --from=web /src/web/dist internal/httpx/dist   # go:embed target
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
      -o /out/puzzy  ./cmd/puzzy && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" \
      -o /out/botfarm ./cmd/botfarm

# 3a — platform runtime (default target)
FROM gcr.io/distroless/static-debian12:nonroot AS app
COPY --from=build /out/puzzy /puzzy
VOLUME /data
ENV PUZZY_DB_PATH=/data/puzzy.db
EXPOSE 8080
USER 65532
ENTRYPOINT ["/puzzy"]

# 3b — bot farm (built with --target botfarm)
FROM gcr.io/distroless/static-debian12:nonroot AS botfarm
COPY --from=build /out/botfarm /botfarm
USER 65532
ENTRYPOINT ["/botfarm"]
```

### 10.2 Configuration (env)

| Var | Default | Purpose |
|---|---|---|
| `PUZZY_PORT` | `:8080` | listen address |
| `PUZZY_DB_PATH` | `./puzzy.db` | SQLite file (phases 1–2) |
| `PUZZY_DB_DRIVER` | `sqlite` | `sqlite` \| `postgres` (phase 3 seam 2 made concrete) |
| `PUZZY_DB_DSN` | — | Postgres DSN when driver=postgres |
| `PUZZY_REGISTRATION` | `open` | `open` / `closed` |
| `PUZZY_DAILY_TZ` | `UTC` | IANA zone; day boundary for dailies |
| `PUZZY_LOG_LEVEL` | `info` | `debug`/`info`/`warn` |
| `PUZZY_RATE_LIMIT` | `on` | `off` for the lab only |
| `PUZZY_PPROF` | `off` | pprof on 127.0.0.1:6060 during experiments |

### 10.3 Phases 1–2 — single node

```bash
docker run -d --name puzzy -p 127.0.0.1:8080:8080 \
  -v puzzy-data:/data --read-only --security-opt no-new-privileges \
  --restart unless-stopped ghcr.io/gray509/puzzy:latest
```

Phase 2 adds the lab's first topology in `deploy/compose/`:
`app` + `prometheus` + `grafana` (app still single replica, SQLite). This is
where dashboards get built and the first load profile runs — against one
node, on purpose.

### 10.4 Phase 3 — scale-out compose topology

`deploy/compose/scaleout.yml`:

```
traefik ──► app (×N via `docker compose up --scale app=3`)
        └─► postgres, prometheus, grafana
```

Traefik labels on the app service (the two lines that matter):

```yaml
labels:
  - traefik.http.routers.app.rule=PathPrefix(`/`)
  # HTTP: plain round-robin
  - traefik.http.services.app.loadbalancer.sticky.cookie=false
  - traefik.http.routers.ws.rule=PathPrefix(`/ws`)
  # WS: pin the connection to one replica for its lifetime
  - traefik.http.services.ws.loadbalancer.sticky.cookie=true
```

Why sticky for `/ws`: the hub is in-process. With round-robin, the two
players of one match can land on different replicas and moves stop
routing. The cookie pins each WS connection to the replica that owns its
hub. HTTP endpoints stay unpinned — any replica can serve them because
sessions and state are in the DB (seams 1, 2, 4). The deliberate failure
and its observation are experiment 4 (§11.3).

### 10.5 Phase 4 — k3s + autoscaling

- **Cluster:** single-node k3s (bundled: metrics-server, Traefik ingress,
  local-path storage). Prometheus + Grafana via the lightweight manifest
  path in `deploy/k3s/` (single Prometheus + Grafana deployment; the full
  `kube-prometheus-stack` helm chart is documented as the heavier standard
  alternative).
- **Workloads:** `Deployment` (app, 2–10 replicas) + `Service` + `Ingress`
  with Traefik sticky annotation on the `/ws` path; Postgres `Deployment`
  with a PVC.
- **HPA baseline (CPU):**

```yaml
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
spec:
  scaleTargetRef: { name: puzzy, kind: Deployment }
  minReplicas: 2
  maxReplicas: 10
  metrics:
    - type: Resource
      resource: { name: cpu, target: { type: Utilization, averageUtilization: 60 } }
```

- **HPA on a custom metric (the interesting experiment):** deploy
  `prometheus-adapter` with a rule mapping `ws_connections_active` into
  `custom.metrics.k8s.io`, then scale on it — connection pressure, not CPU:

```yaml
metrics:
  - type: Pods
    pods:
      metric: { name: ws_connections_active }
      target: { type: AverageValue, averageValue: "200" }
```

- **Lab sizing:** k3s + Prometheus + Grafana + Postgres + N app pods fits a
  2-vCPU / 4 GB VPS for the experiments in §11.3.

### 10.6 Operational care

- **Backups (SQLite):** `sqlite3 /data/puzzy.db ".backup …"` on cron — a hot
  file copy can miss WAL contents. **(Postgres):** `pg_dump` on cron.
- **Upgrades:** pull, restart; migrations run on boot in a transaction.
- **Health:** `/api/health` for the LB and uptime monitors.
- **Fairness observability:** rejected validations logged with reason codes
  so a broken client build is distinguishable from a cheater.

---

## 11. Load lab

The lab exists to answer, with measurements: *what breaks first, when, and
what does the fix actually buy?*

### 11.1 Tools

- **k6** (`tools/load/`) — scripted scenarios, three profiles:
  - `browse.js` — catalog, home, leaderboards (the common idle crowd);
  - `play.js` — login, full wordle daily with think-time between guesses;
  - `match.js` — paired virtual users playing a WS chess game (k6 speaks WS).
  Each profile ramps in stages and fails on thresholds
  (e.g. `http_req_duration: p(95)<300ms`, `http_req_failed<1%`).
- **vegeta** — one-liner endpoint saturation when you want a fixed rate,
  no scripting:
  `echo "GET http://puzzy:8080/api/games" | vegeta attack -rate=500/s -duration=30s | vegeta report`
- **bot farm** — see below; used when the traffic needs to be *real*.

### 11.2 Bot farm (`cmd/botfarm`)

A Go binary (same module, its own Docker target) that behaves like a player:

- Registers `bot_<random>` accounts, logs in (both exercised deliberately —
  registration and argon2 are real costs).
- **Modes:** `--mode=wordle` (plays dailies through the real API),
  `--mode=chess` (pairs with other bots over WS, plays real games),
  `--mode=mixed`.
- **Pacing:** `--bots N`, `--think-time 2s` (sleep between moves — without
  it you're DoS-testing, not load-testing), `--duration 30m`,
  `--url http://traefik`.
- **Report:** games played, moves sent, error counts by type, latency
  histogram — printed at exit, so a run is a self-contained measurement.

It doubles as the project's worker pattern: N containers, each an
independent long-running actor doing units of work against shared
infrastructure — the shape of a queue consumer without needing a queue.

### 11.3 Experiment runbook

Each experiment: **setup → what to watch → the lesson**. Run against the
seeded lab instance (`make seed-lab` creates fresh DB + bot accounts).

| # | Experiment | Watch | Lesson |
|---|---|---|---|
| 1 | **Single-node knee.** Ramp `browse.js` until p95 degrades. | RED board; CPU vs `db_query_duration_seconds`; pprof during the run | Capacity is a curve, not a number; find the *first* bottleneck (it's usually not what you guessed) |
| 2 | **Premature scale on SQLite.** `docker compose up --scale app=3` still on the shared SQLite volume. Ramp again. | `db_errors_total{code="SQLITE_BUSY"}` climbing; latency worse than 1 node | File-local state doesn't scale out — locks are per-file. This is *why* phase 3 exists, observed firsthand |
| 3 | **Postgres migration.** Flip `PUZZY_DB_DRIVER=postgres`, rerun profile 1 at the same ramp. | Same boards, before/after comparison | What a shared DB server buys; the migration mechanics themselves (DDL dialect, driver swap in one package) |
| 4 | **Stickiness on/off.** Bot farm `--mode=chess` with the `/ws` sticky cookie disabled, then enabled. | Match errors, reconnect storms, `ws_connections_active` per replica | Why connection affinity exists; how per-move DB persistence keeps match data intact even while routing breaks |
| 5 | **Roll a node mid-match.** `docker stop` one app replica while bots play. | Matches resume on reconnect; `match.state_json` recovery; zero lost games | Stateless app + DB authority = crash tolerance; the payoff of seam 4 |
| 6 | **Login storm (CPU).** vegeta/k6 heavy on `/api/auth/login`. | CPU saturation at *low* RPS (argon2 is memory-hard); HPA reaction time | Per-request cost is wildly non-uniform; why rate limits exist; why auth deserves its own budget |
| 7 | **Scale on the right signal.** HPA on CPU (60%), then on `ws_connections_active` (avg 200/pod); drive with bot farm `--mode=chess`. | Autoscaler decisions vs the actual pressure | Choose the metric that matches the bottleneck — CPU is a proxy, connections are the load |

---

## 12. Testing strategy

| Layer | Tooling | Covers |
|---|---|---|
| Game rules | `go test`, table-driven | wordle pattern edge cases (duplicate letters!), word-search adjacency, sudoku constraints, chess/checkers perft counts |
| Replay validation | `go test` | legal wins accepted; illegal move / impossible win / sub-floor duration / oversized log rejected |
| HTTP handlers | `httptest` | auth flows, idempotent submissions, rate limits, challenge scoping (practice ≠ daily) |
| Store | `go test` on temp DBs | migrations apply from scratch **and** from prior versions; both dialects once phase 3 lands |
| WS hub | `go test` with fake connections | move serialization, illegal-move rejection, reconnect resume from `state_json` |
| Frontend | Vitest | seeded PRNG determinism, move-log recorder, reducers |
| E2E | Playwright | register → play a wordle daily → stats; two-browser chess game |
| Load smoke | k6 `browse.js` + a 2-bot chess run | in CI nightly against a compose-spun lab; catches perf regressions cheaply |
| Chaos | experiment 5, scripted | node kill mid-match, assert zero lost games |

CI (GitHub Actions): `gofmt` + `go vet` + `staticcheck`, `go test -race ./...`,
web `eslint` + `vitest`, Docker build, image-size gate ≤ 25 MB (fail build if
exceeded — the gate is what keeps "lightweight" true).

---

## 13. Roadmap

**Phase 1 — working platform (one node)**
- **1a Skeleton + wordle:** foundation (config, store, migrations), auth,
  API core (middleware, error envelope, `/api/health`, **`/metrics` from the
  first commit**), registry + wordle engine (vendored public word lists,
  date-derived daily, server-side guess evaluation), SPA shell (login,
  home), wordle UI (board, keyboard, stats, daily resume).
- **1b Solo puzzles:** word search + sudoku (seeded generation, replay
  validation), stats/leaderboard screens.
- **1c Multiplayer:** WS hub, lobby, chess + checkers rules engines,
  per-move persistence, reconnect, invite links.
- Exit criteria: five games playable, CI green, image ≤ 25 MB, `/metrics`
  populated for every route and DB query.

**Phase 2 — lab topology (still one app node)**
Dockerfile targets; compose with app + Prometheus + Grafana; dashboards
(RED/Games/Infra); k6 profiles; experiment 1 (find the single-node knee).

**Phase 3 — scale-out**
Postgres dialect + driver swap behind `internal/store`; `scaleout.yml` with
Traefik (sticky `/ws`); bot farm; experiments 2–5.

**Phase 4 — autoscaling on k3s**
k3s install + manifests; HPA on CPU; prometheus-adapter + HPA on
`ws_connections_active`; experiments 6–7; capacity write-up (numbers,
graphs, conclusions — the artifact that proves the lab worked).

**Future (explicitly out of scope now):** ELO matchmaking, friends,
spectators (the requirement that would justify a Redis backplane), community
game plugins, solitaire/2048/minesweeper, PWA offline shell.

---

## Appendix A — Error codes

| Code | HTTP | Meaning |
|---|---|---|
| `bad_request` | 400 | malformed body/params |
| `unauthorized` | 401 | no/invalid session |
| `forbidden` | 403 | not your resource |
| `not_found` | 404 | unknown game/resource |
| `conflict` | 409 | duplicate submission, username taken |
| `rate_limited` | 429 | bucket exhausted (includes `retryAfter`) |
| `invalid_result` | 422 | submission failed validation (fairness) |

## Appendix B — Glossary

- **Seam** — a cheap present-day constraint whose payoff arrives at
  scale-out (§3).
- **RED metrics** — Rate, Errors, Duration: the minimum health signals for
  any HTTP service.
- **Knee** — the load level where latency starts growing faster than
  throughput; practical capacity is just below it.
- **Sticky session** — LB pins one client's connection to one replica; used
  here only for `/ws`.
- **Backplane** — shared pub/sub (e.g. Redis) letting nodes route messages
  to each other's connections; deliberately deferred.
- **Bot farm** — containerized synthetic players generating realistic
  traffic (§11.2).
- **HPA** — Kubernetes Horizontal Pod Autoscaler; scales replicas from a
  metric signal.
- **Challenge** — a server-issued game instance: identity + seed/secret
  reference + expiry.
- **Replay validation** — re-simulating a submitted move log from the seed
  to prove the result.

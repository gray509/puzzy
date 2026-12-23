# Puzzy Wordle — Game Specification

**Version:** 1.1
**Date:** 2026-12-22
**Supersedes:** v1.0 (2026-12-14) — v1.0 classified answers into three
frequency tiers. v1.1 drops tiering entirely: the frequency corpus now has
exactly one job, the answer admission cut (§2.4, §3).
**Companion to:** `docs/TECH_SPEC.md` (architecture, registry interfaces §5.2,
API conventions §7, observability §8). This document specifies the wordle game
only and defers to the platform spec wherever the two overlap.

---

## 1. Overview

Wordle is the milestone-1a solo game: guess a hidden five-letter word in six
tries; the server holds the secret, scores every guess, and owns all state.
It has two modes:

- **Daily** — one word per UTC day for the whole world; one attempt per user
  per day; streaks and a shared leaderboard.
- **Practice** — unlimited randomly issued words, excluded against the
  player's recent history; invisible to streaks and the daily leaderboard.

### 1.1 Locked decisions

| Decision | Choice | Rationale (short) |
|---|---|---|
| Canonical day | **UTC for everyone** | One word per calendar day worldwide; consistent leaderboards and streaks; matches the platform's UTC timestamps |
| Daily "one sitting" | **Resume within the day, forfeit at rollover** | Refresh never punishes; an unfinished attempt dies at UTC midnight |
| Word sources | **Open English WordNet 2025 + frequency corpus** | Clean licensing (CC-BY 4.0 / MIT), self-contained pipeline, reproducible artifacts |
| Difficulty | **None — one frequency cut decides answers** | Tiers were speculative; answers are simply the most common lemmas above a floor (§2.4), practice is uniform random |
| Word storage | **Embedded text files only; no DB** | Words are shipped content, not runtime state — see §2.1 |
| Answer eligibility | **Lemmas only, never generated inflections** | Matches classic wordle conventions; falls out of the WNDB data model |
| Practice stats | **Separate section in the profile** | Daily streaks stay meaningful; practice volume stays visible |

---

## 2. Word data

### 2.1 Principle: shipped content lives in files, not the database

The dividing line: **if only a release can change it, it is an artifact; if a
request can change it, it is a row.** Word lists are regenerated only by a
deliberate `genwords` run and re-deploy — therefore they are embedded text
files (`go:embed`, per TECH_SPEC §5.4), parsed once at startup into immutable
in-memory maps. The database stores only runtime state (`game_results`,
`users`, `sessions`). The `word_bank` table from migration `00001` is dropped
(§8) — it would be a second copy of the files with a seeding/drift problem
and no reader.

In-memory shape (`internal/games/wordle/bank.go`, built once, never mutated):

```go
answers    []string            // position → word; practice IDs & daily order index into this
answerSet  map[string]int      // word → position
allowed    map[string]struct{} // guess validation, O(1)
dailyOrder []string            // day N → word
```

### 2.2 Upstream sources

| Upstream | Role | License |
|---|---|---|
| Open English WordNet 2025 (WNDB format) | The dictionary: every valid English word, per part of speech | CC-BY 4.0 |
| Frequency list extracted from `wordfreq` (committed as `data/freq.txt`) | Playability signal: how common each word is | MIT |

**Interaction model — bulk download, never an API.** OEWN offers a JSON API
and LMF/RDF exports; both are rejected. Pulling a whole lexicon through a
per-word API is the N+1 mistake in data-pipeline form, and none of the
semantic richness of LMF is needed. The pipeline consumes exactly one bulk
artifact:

```
https://en-word.net/static/english-wordnet-2025.zip      (9.6 MB)
sha256 38b16326159f51853626b7d24a44c453fa88ab33f06fce5ec8fc5996d1c2be93
```

The zip is unpacked into a **gitignored** `upstream/oewn2025/` directory;
`cmd/genwords` takes `-src upstream/oewn2025` and reads only local files —
no HTTP in the tool, builds are offline-capable and deterministic. URL,
hash, extraction date, and per-stage counts are recorded in
`data/SOURCES.md` so any regeneration is pinned and auditable (CC-BY 4.0
requires attribution and noting modifications; the file satisfies both).

### 2.3 WNDB parse rules (verified against the 2025 release)

The zip contains `index.{noun,verb,adj,adv}` (lemmas per part of speech) and
`{noun,verb,adj}.exc` (irregular inflections, `form base` pairs — e.g.
`dying die`).

- **Index files**: a CC-BY 4.0 license header, then space-separated records.
  Lemma is field 0 (example: `crane n 2 3 @ ~ + 2 0 02503183 01647467`).
  Keep only lemmas matching `^[a-z]{5}$`. This single regex implements every
  filter we need — it drops multi-word lemmas (`freeze_off`), hyphenated and
  apostrophe forms, capitals, and wrong lengths (58,974 such lines in the
  2025 release).
- **Exception files**: field 0 kept if it is exactly five letters.

### 2.4 The pipeline

```
upstream/oewn2025 index.*      → 5-letter lemma union              (measured: 4,515)
upstream/oewn2025 *.exc        → 5-letter irregular forms          (measured: 229)
regular-inflection generator   → 5-letter forms from short bases
                                  (2,723 four-letter + 1,168 three-letter lemmas
                                   feed the rules: +s/+es, +d/+ed, e-drop/-ing,
                                   consonant doubling; only 5-letter outputs kept)
        ─────────────────────────────────────────────────────►  allowed.txt
allowed lemmas ∩ freq.txt      → answer admission cut             (floor measured: 914)
                                   keep lemmas with rank ≤ -max-rank
                                   (default 20,000; tuned per regeneration, §2.6)
        ─────────────────────────────────────────────────────►  answers.txt (word<TAB>rank)
cmd/gendaily: Fisher–Yates over answers, fixed seed, preserve assigned slots
        ─────────────────────────────────────────────────────►  daily_order.txt
```

Answers ⊆ allowed is guaranteed by construction (answers are lemmas, and
every lemma is in allowed). The irregular forms (`went`, `geese`) come from
the `.exc` files; the regular ones (`cranes`, `roped`, `acted`) are
rule-generated; both are **allowed guesses but never answers** — except
lexicalized forms such as `links` (the golf course), which are genuine
lemmas in their own right and remain answer-eligible. Classic wordle's
"no trivial plurals" convention is a property of the data model, not a
hand-enforced rule.

### 2.5 Artifacts (committed under `internal/games/wordle/data/`)

| File | Format | Mutability rule |
|---|---|---|
| `allowed.txt` | one word per line, sorted | Regenerated wholesale |
| `answers.txt` | `word<TAB>rank` per line | **Append-only by position** — existing lines never reorder; ranks may be corrected in place; new words appended |
| `daily_order.txt` | one word per line, positional | Regeneration must preserve already-assigned slots (`gendaily -preserve <slots>`) |
| `freq.txt` | `word<TAB>rank` | Build input for `genwords`; committed for reproducibility |
| `SOURCES.md` | provenance | URL, sha256, date, counts, license notices |
| `allowlist-extra.txt` | one word per line | Optional manual additions to `allowed` (see tradeoff below) |

**Why `answers.txt` is append-only by position:** practice challenge IDs sign
a position into this list (§5). Reordering existing lines would silently remap
every issued-but-unplayed practice challenge to a different word. The `rank`
column preserves reviewability-by-frequency without needing the file itself
sorted — diffing a regeneration shows word additions and rank corrections in
one reviewable hunk.

### 2.6 Measured baselines (2025 release, Dec 2026 verification)

| Metric | Value |
|---|---|
| 5-letter lemmas (union of noun 3,504 / verb 1,203 / adj 1,000 / adv 123) | 4,515 |
| 5-letter irregular forms in `.exc` | 229 |
| Projected `allowed.txt` | ~8,000 |
| `answers.txt` floor (with the weak google-10k stand-in list) | 914 |
| Projected `answers.txt` with the `wordfreq` source | ~1,500–2,500 |

Two empirical findings that shaped this spec:

1. **The sources clean each other.** The raw frequency list is web text
   full of proper nouns (`aaron`, `alice`, `allen`); all of them vanish at
   the intersection because the OEWN core lexicon simply does not contain
   them. Frequency data lacks discipline; the lexicon lacks commonness; the
   intersection has both.
2. **The answer tail is benign.** The least-common band of the measured
   intersection reads `quilt, choir, daisy, marsh, flour` — all playable.
   The one-time manual eyeball pass over the tail of a regeneration is
   expected to be quick; it is a planned human step, not automation.

**Known tradeoff:** ~8,000 allowed words is stricter than classic wordle's
~13,000. Obscure-but-real guesses (mostly interjections, which WordNet does
not carry) will be rejected more often. Mitigation, only if playtesting
shows it annoys: `allowlist-extra.txt`, unioned into `allowed` at build
time. Deliberately not pre-populated.

Answer-pool size drives the daily cycle length (§4): 914 → ~2.5 years;
~2,000 → ~5.5 years. `genwords` prints its yield so the frequency floor is
a data-driven decision each regeneration.

---

## 3. Difficulty: not a concept in v1

There are no difficulty tiers. The frequency corpus has exactly one job:
the admission cut that decides which lemmas become answers (§2.4). Practice
issuance is uniform random over unplayed answers; the daily draws from the
full list.

The cut is an **admission gate, not a membership rule**: once a word is an
answer, its position is frozen (§2.5), so a regeneration can add words but
never remove or reorder them. Changing `-max-rank` later only affects which
new candidates get in.

If tiers are ever wanted (say, a "gentle warm-up" practice option), they are
pure metadata: `genwords` can retro-emit a tier column for existing answers
without moving a single position, and every contract in this spec holds.

---

## 4. Daily challenge

### 4.1 The daily is a pure function of the date

Nothing is "picked" each day — no scheduler, no `today's word` row, no cron.
The whole schedule is a committed artifact:

```
dayIndex(t)   = whole days between wordleEpoch and t.UTC()
dailyWord(N)  = daily_order.txt[N]            (N < len; wrap = N mod len)
challenge_id  = "wordle:" + t.UTC().Format("2006-01-02")
expires       = next UTC midnight
```

`wordleEpoch` is a compile-time constant in `internal/games/wordle/day.go`
set to the date daily #1 goes live. It is immutable after launch: changing
it remaps every past day.

Day computation lives in exactly one function so the timezone policy is a
one-line change if ever revisited (it will not be: local-midnight dailies
make the challenge ID user-dependent and break leaderboards, streaks, and
the shared-word property — a non-goal, §14).

### 4.2 Repeat and exhaustion policy

- No word repeats until the full order is consumed (~2.5–5.5 years, §2.6).
- Before exhaustion, **extend the pool**: `genwords` appends new answers,
  `gendaily -preserve <slots>` deals the new words into future slots only.
  Positional indexing means past days are never disturbed.
- If exhausted anyway (no one extended in time), wrap: `N mod len`. An
  acceptable, years-late failure mode; the append path makes it unlikely.

### 4.3 Past dailies

Past days are identified by the date in `challenge_id`, so results and
stats persist naturally with no cleanup. Past words are never re-issued until
wrap. Archive replay of past dailies is a future feature (its own id scheme,
`wordle:archive:...`), explicitly out of scope for v1 (§14).

---

## 5. Practice (non-daily) challenges

### 5.1 Stateless signed challenge IDs

Practice words never leave the server and never touch the DB until played:

```
challenge_id = "wordle:practice:<pos>:<issued>:<hmac16>"
hmac16       = hex(HMAC-SHA256(key, "practice|<pos>|<userID>|<issued>"))[:16]
issued       = unix seconds at issuance
key          = sha256("wordle-practice-hmac:" + PUZZY_JWT_SECRET)
```

`<issued>` travels inside the signed payload so the 7-day expiry is
stateless — no row exists to check against (an abandoned practice game
leaves zero rows), yet a stale cached ID is still verifiably expired.

- `<pos>` indexes `answers.txt` — stable because the file is append-only by
  position (§2.5).
- The HMAC key is domain-separated from the JWT secret (never reuse a raw
  signing key for two purposes). Deriving it from an existing config value
  adds no new environment variable; a dedicated `PUZZY_WORDLE_HMAC_SECRET`
  remains an option if the day arrives that secrets rotate independently.
- On every guess the server re-verifies the HMAC: the challenge is
  user-bound (another user's ID cannot play it) and tamper-proof (a modified
  position fails the check).
- **Abandoned practice games leave zero rows.** No DB write happens until
  the first guess; there is nothing to garbage-collect.
- Signed IDs expire after 7 days; a stale ID in a client cache simply gets
  replaced on the next top-up.

### 5.2 Issuance

`GET /api/games/wordle/challenge?count=N` (N ≤ 5) returns fresh signed
challenges in one round-trip. Issuance:

1. Exclude words the user already has a `game_results` row for (parse
   `detail` of the user's recent wordle results — a few hundred rows at
   most; at this scale, no extra schema needed). This both keeps practice
   fresh and guarantees no cached challenge can resolve to an
   already-played (idempotency-dead) word.
2. Pick uniformly at random over the remaining answers, sign, return.

Practice results are excluded from the daily leaderboard and never affect
streaks; the `mode` column (§8) keeps the query clean.

---

## 6. Guess verification (secret comparison)

Per TECH_SPEC §5.3: the word never leaves the server, so there is almost
nothing to falsify. One endpoint serves both modes — the challenge ID
distinguishes daily from practice:

`POST /api/games/wordle/guess {challengeId, guess}` →

1. **AuthN** (required; mutating route → CSRF checks per TECH_SPEC §7).
2. **Load or create** the in-progress row for `(user_id, 'wordle', challenge_id)`.
3. **Rollover (daily only):** if the challenge's day has ended, lazily
   finalize the stale row as **lost** (the one-sitting rule) and reply
   `410 challenge_expired`.
4. **Validate the guess:** exactly five letters, present in `allowed`.
   Otherwise `422 invalid_word` — it **does not consume a guess**.
5. **Compute the pattern server-side** (the algorithm below), append to
   `detail`, persist. A page reload resumes from this state.
6. **Finalize on resolution:** win on match (score = guess count, 1–6), loss
   on the sixth miss (score = 7, a sentinel worse than any win — "lower is
   better" ordering stays total). Write the answer into `detail` (the game is
   over; the word enables the recap screen), set `won`.
7. Guesses on a finalized challenge → `409 already_finished`. The
   `UNIQUE(user_id, game_slug, challenge_id)` key makes the whole submission
   path idempotent — double-submits and retries cannot create duplicate rows.
8. Rate limit: ~30 guesses/min/user. Six guesses per game makes brute force
   pointless; the limit just keeps bots polite.

`duration_ms` is measured **server-side** — finalize time minus the
in-progress row's `created_at` (first guess). The client never reports
duration for wordle.

Wordle does not use the generic `POST /api/games/:slug/results` route: that
route exists for replay-validated games (wordsearch, sudoku). Wordle's
gameplay endpoint *is* its submission path — one code path, no client-trusted
state anywhere. The `SoloGame.ValidateResult` registry method is implemented
as the finalize-from-stored-state step used internally by `/guess`.

### 6.1 The pattern algorithm

The only subtle logic in the game. Two passes, per TECH_SPEC's
secret-comparison model:

1. **Greens first:** mark every position where guess and answer match, and
   decrement a per-letter budget of the answer's remaining letters.
2. **Yellows second, budget-capped:** a non-green position is yellow only if
   the answer still has an unclaimed occurrence of that letter; otherwise
   gray.

Canonical duplicate case (a table-driven test, not a comment, stays the
source of truth): guess `EERIE` against answer `ERASE` →
`[green, gray, yellow, gray, green]`. The answer holds two E's, and the
greens at both ends claim them — so neither middle E earns anything; the
R still earns its yellow from the unclaimed budget. The complementary
case is `SLEET` against `STONE` → `[green, gray, yellow, gray, yellow]`:
the answer's single E is claimed by the first guess E, so the second E
is gray, while the unrelated T claims its own budget slot.

*(Spec erratum, v1.1: this example originally read
`[green, yellow, gray, gray, gray]` — an arithmetic slip that missed the
green at position 4. Hand-verify examples before they become test
expectations.)*

### 6.2 In-progress state (`game_results.detail`)

```jsonc
// while live — no answer stored; the word is derivable (daily: date →
// daily_order; practice: signed position), so even a DB dump of this row
// reveals nothing beyond what the client already saw
{ "status": "in_progress", "guesses": ["crane"], "patterns": [[0,1,2,2,0]] }

// finalized — answer stored now: the game is over, and the recap screen
// (§7) needs it; also the input for practice exclusion (§5.2)
{ "status": "won", "answer": "spilt", "guesses": ["crane","spilt"],
  "patterns": [[0,1,2,2,0],[2,2,2,2,2]] }
```

Pattern encoding: 0 = gray, 1 = yellow, 2 = green.

Honest limitation, stated once: a player who looks the answer up online is
undetectable. That is unsolvable for any shared-answer game; treating it as
a security problem would be over-engineering (§14).

---

## 7. Stats, streaks, recent plays

All computed from `game_results` (runtime state — the DB earns its keep
here):

- **`GET /api/stats/wordle`** — daily block: played, win %, current streak,
  guess distribution, last 30. Streak = consecutive UTC days with `won=1`
  for rows where `mode='daily'`; a skipped or lost day breaks it.
- **Practice block, same response, separate section**: played, win %. Never
  merged into streaks or the daily distribution (§1.1).
- **Recent plays feed** — last N results rendered from `detail` (patterns +
  answer for finished games).
- **Leaderboards** — unchanged from TECH_SPEC §7 (`won desc, score asc`),
  daily challenges only; practice has no leaderboard in v1.

---

## 8. Data model changes — migration `00002_wordle.sql`

```sql
-- +goose Up
ALTER TABLE game_results ADD COLUMN mode TEXT NOT NULL DEFAULT 'daily';
CREATE INDEX idx_results_user_mode ON game_results(user_id, game_slug, mode, created_at);
DROP TABLE word_bank;

-- +goose Down
CREATE TABLE word_bank (
    word       TEXT PRIMARY KEY,
    length     INTEGER NOT NULL,
    difficulty INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_bank_length ON word_bank(length, difficulty);
ALTER TABLE game_results DROP COLUMN mode;
```

- **`mode` (daily|practice)** lets stats and leaderboards filter without
  string-sniffing `challenge_id` prefixes, which break the first time the
  ID format evolves.
- **`word_bank` is dropped**: unused under files-as-source-of-truth (§2.1),
  and wordsearch (milestone 1b) will want the same embedded-file treatment
  for the same reasons. Nothing references it — the sqlc query set covers
  only `users` and `sessions` — so the drop is clean; run `sqlc generate`
  after the migration as the orphan check.
- **Sync task for the implementer:** `docs/TECH_SPEC.md` §6 still documents
  `word_bank` in its data model — edit that schema block in the same slice
  so the two specs never contradict each other.

---

## 9. API (delta over TECH_SPEC §7)

Envelope, auth, and CSRF conventions all inherited from the platform spec.

| Method | Path | Auth | Notes |
|---|---|---|---|
| GET | `/api/games/wordle/daily` | ✓ | `{challenge:{id,expires}, status:{state:none\|in_progress\|finished, guesses, patterns, result?}}` — one call restores the whole board |
| POST | `/api/games/wordle/guess` | ✓ | `{challengeId, guess}` → `{pattern, guessIndex, done, won}`; flow in §6 |
| GET | `/api/games/wordle/challenge` | ✓ | `?count=1..5` → `{challenges:[{id,expires}]}` (practice) |
| GET | `/api/stats/wordle` | ✓ | daily block + practice block (§7) |

The wordle-specific `daily` route supersedes the generic
`GET /api/games/:slug/daily` for this game: the response embeds personal
state, so it requires auth and lives under the game's own path. `/guess` is
wordle's gameplay and submission path in one (§6); the generic
`/:slug/results` route is not wired for wordle.

Error codes: `invalid_word` (422), `challenge_expired` (410),
`already_finished` (409), `not_found` / `bad_request` per platform
conventions.

---

## 10. Frontend (milestone with the SPA, `web/src/games/wordle/`)

- **Wordle-like look, own palette** (no NYT assets): 6×5 tile grid, physical
  and on-screen keyboard with key coloring, staggered tile-flip reveal,
  shake-on-invalid, toast bar. Help modal on first visit; stats modal with
  distribution histogram, streaks, and countdown to the next daily.
- **Mode select**: Daily card (streak, countdown, "already played today"
  result state) vs Practice card (plays from cache; no options in v1).
- **The 5-challenge cache**: up to five un-played practice IDs in
  `localStorage`, topped up with one batch request on load and after each
  completed practice game. The client never holds words — only opaque
  signed IDs — so the cache is reload-proof and cheat-proof by
  construction.
- **One sitting (daily)**: server-side state means a reload resumes
  exactly mid-board within the UTC day. The UI warns when starting within
  ~10 minutes of rollover; after rollover the attempt is forfeit (§6, step 3),
  and the client renders the countdown to next UTC midnight in *local*
  time for display only.

---

## 11. Observability

Every binary speaks Prometheus from its first commit (TECH_SPEC §8):

```
puzzy_wordle_guesses_total{result="invalid|accepted|win|loss"}
puzzy_wordle_practice_issued_total
puzzy_wordle_daily_served_total
```

Counter labels double as a free health check: a spike in
`result="invalid"` usually means an `allowed.txt` regression, not
suddenly worse players.

---

## 12. Testing

Table-driven Go tests, in the style of the existing `internal/api` suites:

- **Pattern**: the duplicate-letter tables (§6.1) — `EERIE/ERASE` and
  siblings; greens-claim-budget semantics.
- **Morphology** (`genwords`): `walk→walks/walked`, `crane→cranes`,
  `rope→roped`, `box→boxes`, `act→acted`, `die→dying` (exception list),
  e-drop and doubling edge cases; only-5-letter-outputs kept.
- **Day determinism**: same UTC timestamp → same word; rollover at exactly
  midnight; epoch immutability documented in the test.
- **Guess flow**: invalid guess consumes nothing; finalization idempotent
  (double-submit → one row); `409` after finalize; lazy forfeit produces a
  lost row for a stale in-progress daily.
- **Practice**: HMAC tamper rejected; cross-user challenge rejected;
  expired signed ID rejected; exclusion list works; issuance never returns
  a word the user already played.
- **Streaks**: a skipped or lost day breaks it; practice rows never
  counted.

---

## 13. Implementation order

1. **Data slice**: migration `00002` (+ `TECH_SPEC.md` §6 sync edit),
   `cmd/genwords`, `cmd/gendaily`, committed artifacts under
   `internal/games/wordle/data/` incl. `SOURCES.md`. Done when: `sqlc
   generate` clean, artifacts committed, counts printed and tail eyeballed.
2. **Game package**: `internal/games/wordle/{wordle,day,pattern,bank,practice}.go`
   with the §12 test suites; registered via `init()` (TECH_SPEC §5.4
   checklist). Done when: `go test ./...` green with no DB dependency
   beyond the api-level tests.
3. **API slice**: the three endpoints wired into `main.go`'s chi router,
   in-progress/finalize persistence through the sqlc layer, rate limit,
   counters. Done when: manual daily+practice playthrough over HTTP
   behaves per §6/§9.
4. **Frontend slice**: with the SPA milestone, per §10.

Slices 1–3 are backend-only and land without any `web/` code existing.

---

## 14. Non-goals and future hooks

- **v1 non-goals**: past-daily archive replay; local-timezone dailies;
  anti-lookup cheating (unsolvable for shared-answer games — §6);
  admin word editing at runtime.
- **The flip condition for a DB word table** (§2.1's rule, made explicit):
  the day a feature lets words change *between releases* — an admin
  console that adds or censors words without a deploy, crowdsourced
  difficulty ratings, per-user custom word lists — words cross the
  artifact/row line and earn a table. The embedded files then become its
  seed source, so nothing built above is wasted.
- **Future hooks, deliberately cheap**: `allowlist-extra.txt` (§2.6);
  retro-emitted tier metadata if practice ever wants a warm-up option (§3);
  archive mode id scheme (§4.3).

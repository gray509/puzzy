-- name: GetGameResult :one
SELECT id, user_id, game_slug, challenge_id, mode, won, score, duration_ms,
       COALESCE(detail, '') AS detail, created_at
FROM game_results
WHERE user_id = ? AND game_slug = ? AND challenge_id = ?;

-- name: CreateGameResult :one
INSERT INTO game_results (user_id, game_slug, challenge_id, mode, won, score, duration_ms, detail)
VALUES (?, ?, ?, ?, 0, 0, 0, ?)
RETURNING id, user_id, game_slug, challenge_id, mode, won, score, duration_ms,
          COALESCE(detail, '') AS detail, created_at;

-- name: UpdateGameResultDetail :execrows
-- Compare-and-swap on the previous detail: two concurrent guesses on the
-- same challenge cannot both append; the loser's write affects 0 rows and
-- the handler answers 409. This is the whole concurrency story for a
-- single-node deployment.
UPDATE game_results
SET detail = ?
WHERE user_id = ? AND game_slug = ? AND challenge_id = ? AND detail = ?;

-- name: FinalizeGameResult :execrows
UPDATE game_results
SET won = ?, score = ?, duration_ms = ?, detail = ?
WHERE user_id = ? AND game_slug = ? AND challenge_id = ?;

-- name: ListRecentGameResults :many
-- Newest-first feed; also the practice exclusion source (positions are
-- parsed from practice challenge_ids, WORDLE_SPEC 5.2).
SELECT challenge_id, won, score, COALESCE(detail, '') AS detail, created_at
FROM game_results
WHERE user_id = ? AND game_slug = ?
ORDER BY created_at DESC, id DESC
LIMIT ?;

-- name: ListGameResultsByMode :many
-- All results of one mode for a user. Ordered by challenge_id: for daily
-- ids ("wordle:YYYY-MM-DD") lexicographic order is chronological order,
-- and streak computation needs consecutive days, not insert order.
-- detail is included so in-flight rows (status "in_progress") can be
-- distinguished from finished ones in the stats layer.
SELECT challenge_id, won, score, COALESCE(detail, '') AS detail, created_at
FROM game_results
WHERE user_id = ? AND game_slug = ? AND mode = ?
ORDER BY challenge_id;

-- name: ListStaleDailyResults :many
-- In-progress dailies from days that have rolled over (WORDLE_SPEC 6,
-- step 3): lazily finalized as lost. challenge_id < today's id is a
-- lexicographic date comparison.
SELECT challenge_id, COALESCE(detail, '') AS detail, created_at
FROM game_results
WHERE user_id = ? AND game_slug = ? AND mode = 'daily' AND won = 0
  AND challenge_id < ?
  AND detail LIKE '%"status":"in_progress"%'
ORDER BY challenge_id;

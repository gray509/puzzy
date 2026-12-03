-- +goose Up

CREATE TABLE users (
    id            TEXT    PRIMARY KEY NOT NULL,   -- uuid, generated app-side
    username      TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT    NOT NULL,              -- argon2id, PHC string
    is_admin      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE sessions (
    token_hash TEXT PRIMARY KEY,                 -- sha256(token)
    user_id    TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT    NOT NULL,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);
CREATE INDEX idx_sessions_user ON sessions(user_id);

CREATE TABLE game_results (
    id           INTEGER PRIMARY KEY,
    user_id      TEXT    NOT NULL REFERENCES users(id),
    game_slug    TEXT    NOT NULL,
    challenge_id TEXT    NOT NULL,               -- "wordle:2026-09-21"
    won          INTEGER NOT NULL,
    score        INTEGER NOT NULL,                -- wordle: guesses used; lower = better
    duration_ms  INTEGER NOT NULL,
    detail       TEXT,                           -- JSON: patterns, in-progress state, …
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    UNIQUE (user_id, game_slug, challenge_id)     -- idempotent submissions
);
CREATE INDEX idx_results_board ON game_results(game_slug, challenge_id, score);
CREATE INDEX idx_results_user ON game_results(user_id, game_slug, created_at);

CREATE TABLE word_bank (
    word       TEXT PRIMARY KEY,
    length     INTEGER NOT NULL,
    difficulty INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_bank_length ON word_bank(length, difficulty);

-- +goose Down

DROP TABLE word_bank;
DROP TABLE game_results;
DROP TABLE sessions;
DROP TABLE users;

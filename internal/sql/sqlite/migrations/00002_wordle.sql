-- +goose Up

-- WORDLE_SPEC §8: wordle results are daily|practice, so stats and
-- leaderboards filter on a real column instead of sniffing
-- challenge_id prefixes (which break the first time the ID format
-- evolves).
ALTER TABLE game_results ADD COLUMN mode TEXT NOT NULL DEFAULT 'daily';
CREATE INDEX idx_results_user_mode ON game_results(user_id, game_slug, mode, created_at);

-- WORDLE_SPEC §2.1: word lists are shipped content (embedded text
-- files), not runtime state. The table would be a second copy of the
-- files with a seeding/drift problem and no reader.
DROP TABLE word_bank;

-- +goose Down

-- SQLite refuses DROP COLUMN while an index references the column,
-- so the rollback drops the index first.
DROP INDEX idx_results_user_mode;
ALTER TABLE game_results DROP COLUMN mode;

-- Restore 00001's definition verbatim: goose Down must reverse to the
-- historical schema, not to a "cleaned up" version of it.
CREATE TABLE word_bank (
    word       TEXT PRIMARY KEY,
    length     INTEGER NOT NULL,
    difficulty INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX idx_bank_length ON word_bank(length, difficulty);

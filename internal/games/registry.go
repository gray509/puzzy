package games

import (
	"encoding/json"
	"sync"
	"time"
)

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
	ID      string    `json:"id"` // "wordle:2026-09-21", "sudoku:seed:17"
	Seed    uint64    `json:"seed"`
	Expires time.Time `json:"expires"`
}

type Submission struct {
	ChallengeID string            `json:"challengeId"`
	Moves       []json.RawMessage `json:"moves"` // move log for replay games
	DurationMS  int64             `json:"durationMs"`
}

type Result struct {
	Won    bool            `json:"won"`
	Score  int64           `json:"score"`
	Detail json.RawMessage `json:"detail,omitempty"`
}

var (
	mu     sync.RWMutex
	bySlug = map[string]SoloGame{}
)

// Register is called from each game package's init().
func Register(g SoloGame) {
	mu.Lock()
	defer mu.Unlock()
	slug := g.Meta().Slug
	if _, dup := bySlug[slug]; dup {
		panic("games: duplicate slug " + slug)
	}
	bySlug[slug] = g
}

func Get(slug string) (SoloGame, bool) {
	game, ok := bySlug[slug]
	return game, ok
}

func All() []SoloGame {
	games := make([]SoloGame, 0)
	for k := range bySlug {
		games = append(games, bySlug[k])
	}
	return games
}

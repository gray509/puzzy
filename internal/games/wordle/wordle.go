// Package wordle implements the wordle game per docs/WORDLE_SPEC.md.
// The server owns every secret and every state transition; the client
// only ever submits guesses.
package wordle

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/gray509/puzzy/internal/games"
)

// Slug identifies the game in the registry and in game_results.
const Slug = "wordle"

// MaxGuesses is the attempt limit per challenge.
const MaxGuesses = 6

func init() {
	games.Register(wordleGame{})
}

// ErrUseGuessEndpoint documents the one deliberate deviation from the
// registry's replay-validation shape (WORDLE_SPEC §6): wordle's gameplay
// endpoint IS its submission path. The generic POST /api/games/:slug/results
// route is for replay-validated games (wordsearch, sudoku); wordle
// results are produced exclusively by POST /api/games/wordle/guess, whose
// handler applies ApplyGuess/Finalize against server-stored state.
var ErrUseGuessEndpoint = errors.New("wordle: results are produced by POST /api/games/wordle/guess")

type wordleGame struct{}

func (wordleGame) Meta() games.Meta {
	return games.Meta{
		Slug:        Slug,
		Title:       "Wordle",
		Description: "Guess the five-letter word in six tries. New daily word every day (UTC), unlimited practice.",
		Mode:        games.ModeSolo,
		Daily:       true,
	}
}

// DailyChallenge is a pure function of the date (WORDLE_SPEC §4.1):
// no word is stored or "picked"; the descriptor alone goes to clients.
func (wordleGame) DailyChallenge(day time.Time) (games.Challenge, error) {
	return games.Challenge{
		ID:      ChallengeID(day),
		Expires: NextMidnightUTC(day),
	}, nil
}

func (wordleGame) ValidateResult(ch games.Challenge, sub games.Submission) (games.Result, error) {
	return games.Result{}, ErrUseGuessEndpoint
}

// --- persisted per-challenge state (game_results.detail, WORDLE_SPEC §6.2)

const (
	StatusInProgress = "in_progress"
	StatusWon        = "won"
	StatusLost       = "lost"
)

// State is the JSON stored in game_results.detail. While live it carries
// no answer: the word stays derivable server-side (daily: date ->
// daily_order; practice: signed position), so even a DB dump of an
// in-progress row reveals nothing beyond what the client already saw.
type State struct {
	Status   string   `json:"status"`
	Answer   string   `json:"answer,omitempty"` // set at finalize, for the recap screen
	Guesses  []string `json:"guesses"`
	Patterns [][]int  `json:"patterns"`
}

func NewState() State {
	return State{Status: StatusInProgress}
}

func (s *State) Finished() bool {
	return s.Status == StatusWon || s.Status == StatusLost
}

// Won reports the final outcome. Meaningless on an in-progress state.
func (s *State) Won() bool { return s.Status == StatusWon }

// Score: guesses used on a win (1-6); the 7 sentinel on a loss keeps
// "lower is better" a total order (WORDLE_SPEC §6, step 6).
func (s *State) Score() int {
	if s.Status == StatusWon {
		return len(s.Guesses)
	}
	return 7
}

// ApplyGuess appends one server-verified guess and resolves the state.
// The guess must already be validated (five letters, in allowed.txt);
// the answer comes from the server's own lookup, never the client.
// Returns this guess's pattern.
func (s *State) ApplyGuess(guess, answer string) []int {
	p := Pattern(guess, answer)
	s.Guesses = append(s.Guesses, guess)
	s.Patterns = append(s.Patterns, p[:])
	switch {
	case guess == answer:
		s.Status = StatusWon
		s.Answer = answer
	case len(s.Guesses) >= MaxGuesses:
		s.Status = StatusLost
		s.Answer = answer
	}
	return p[:]
}

func (s *State) Marshal() string {
	b, err := json.Marshal(s)
	if err != nil {
		// State contains only strings and ints; marshal cannot fail.
		panic("wordle: marshal state: " + err.Error())
	}
	return string(b)
}

func UnmarshalState(detail string) (State, error) {
	var s State
	if err := json.Unmarshal([]byte(detail), &s); err != nil {
		return State{}, err
	}
	return s, nil
}

// Forfeit marks a stale in-progress daily as lost (WORDLE_SPEC §6, step 3:
// the one-sitting rule — an unfinished attempt dies at UTC rollover).
func (s *State) Forfeit() {
	s.Status = StatusLost
}

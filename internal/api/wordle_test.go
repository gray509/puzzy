package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gray509/puzzy/internal/games/wordle"
)

// frozen is the test clock anchor: launch day (epoch day 0) at noon UTC.
var frozen = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

// newWordleTestAPI returns an API with a frozen clock — the daily flow's
// rollover behavior is only testable with a controllable "now".
func newWordleTestAPI(t *testing.T) *API {
	t.Helper()
	a := newTestAPI(t)
	at := frozen
	a.now = func() time.Time { return at }
	return a
}

// registerAndLogin seeds a user through the production handlers and
// returns their bearer token and id.
func registerAndLogin(t *testing.T, a *API, username string) (token, userID string) {
	t.Helper()
	if rec := postUser(a, `{"username":"`+username+`","password":"correcthorse"}`); rec.Code != http.StatusCreated {
		t.Fatalf("register %s: %d %s", username, rec.Code, rec.Body)
	}
	rec := postLogin(a, `{"username":"`+username+`","password":"correcthorse"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("login %s: %d %s", username, rec.Code, rec.Body)
	}
	var body struct {
		Token string `json:"token"`
		User  struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Token, body.User.ID
}

func doAuthed(a *API, method, path, token, body string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	a.RequireAuth(route(a, path))(rec, req)
	return rec
}

// route maps a request path to its handler the way main.go wires the
// router, so tests exercise the production wiring, not a parallel one.
func route(a *API, path string) http.HandlerFunc {
	switch {
	case strings.HasPrefix(path, "/api/games/wordle/daily"):
		return a.WordleDaily
	case strings.HasPrefix(path, "/api/games/wordle/challenge"):
		return a.WordleChallenge
	case strings.HasPrefix(path, "/api/stats/wordle"):
		return a.WordleStats
	default:
		return a.WordleGuess // POST /api/games/wordle/guess
	}
}

type dailyBody struct {
	Ok        bool `json:"ok"`
	Challenge struct {
		ID      string    `json:"id"`
		Expires time.Time `json:"expires"`
	} `json:"challenge"`
	Status struct {
		State    string   `json:"state"`
		Guesses  []string `json:"guesses"`
		Patterns [][]int  `json:"patterns"`
		Won      *bool    `json:"won"`
		Score    *int64   `json:"score"`
		Answer   string   `json:"answer"`
	} `json:"status"`
}

type guessBody struct {
	Ok         bool   `json:"ok"`
	Pattern    []int  `json:"pattern"`
	GuessIndex int    `json:"guessIndex"`
	Done       bool   `json:"done"`
	Won        bool   `json:"won"`
	Score      *int64 `json:"score"`
}

func postGuess(a *API, token, challengeID, guess string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"challengeId": challengeID, "guess": guess})
	return doAuthed(a, http.MethodPost, "/api/games/wordle/guess", token, string(body))
}

func getDaily(t *testing.T, a *API, token string) dailyBody {
	t.Helper()
	rec := doAuthed(a, http.MethodGet, "/api/games/wordle/daily", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("daily: %d %s", rec.Code, rec.Body)
	}
	var body dailyBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestWordleEndpointsRequireAuth(t *testing.T) {
	a := newWordleTestAPI(t)
	for _, path := range []string{
		"/api/games/wordle/daily",
		"/api/games/wordle/challenge",
		"/api/stats/wordle",
	} {
		rec := doAuthed(a, http.MethodGet, path, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s without token: %d, want 401", path, rec.Code)
		}
	}
	rec := postGuess(a, "", wordle.ChallengeID(frozen), "crane")
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("guess without token: %d, want 401", rec.Code)
	}
}

func TestWordleDailyFlow(t *testing.T) {
	a := newWordleTestAPI(t)
	token, _ := registerAndLogin(t, a, "dailyplayer")
	answer, _ := wordle.DailyWord(0) // launch day: the test knows the schedule

	t.Run("fresh day: state none", func(t *testing.T) {
		body := getDaily(t, a, token)
		if body.Status.State != "none" {
			t.Errorf("state = %q, want none", body.Status.State)
		}
		if body.Challenge.ID != "wordle:2026-12-22" {
			t.Errorf("challenge id = %q", body.Challenge.ID)
		}
	})

	t.Run("invalid guess consumes nothing", func(t *testing.T) {
		id := getDaily(t, a, token).Challenge.ID
		rec := postGuess(a, token, id, "zzzzz")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid guess: %d %s", rec.Code, rec.Body)
		}
		rec = postGuess(a, token, id, wrongWord(answer)) // wrong but real
		if rec.Code != http.StatusOK {
			t.Fatalf("first real guess: %d %s", rec.Code, rec.Body)
		}
		var body guessBody
		json.Unmarshal(rec.Body.Bytes(), &body)
		if body.GuessIndex != 0 {
			t.Errorf("guessIndex = %d, want 0 (invalid guess was free)", body.GuessIndex)
		}
		if body.Done {
			t.Error("done after one wrong guess")
		}
	})

	t.Run("resume mid-board via daily GET", func(t *testing.T) {
		body := getDaily(t, a, token)
		if body.Status.State != "in_progress" {
			t.Fatalf("state = %q, want in_progress", body.Status.State)
		}
		if len(body.Status.Guesses) != 1 || body.Status.Guesses[0] != wrongWord(answer) {
			t.Errorf("guesses = %v", body.Status.Guesses)
		}
	})

	t.Run("win, then idempotent 409", func(t *testing.T) {
		id := getDaily(t, a, token).Challenge.ID
		rec := postGuess(a, token, id, answer)
		if rec.Code != http.StatusOK {
			t.Fatalf("winning guess: %d %s", rec.Code, rec.Body)
		}
		var body guessBody
		json.Unmarshal(rec.Body.Bytes(), &body)
		if !body.Done || !body.Won || body.Score == nil || *body.Score != 2 {
			t.Errorf("final guess response = %+v", body)
		}
		if got := patternOf(rec); !samePattern(got, wordle.Pattern(answer, answer)) {
			t.Errorf("win pattern = %v", got)
		}

		rec = postGuess(a, token, id, answer)
		if rec.Code != http.StatusConflict {
			t.Errorf("post-win guess: %d, want 409", rec.Code)
		}

		daily := getDaily(t, a, token)
		if daily.Status.State != "finished" || daily.Status.Won == nil || !*daily.Status.Won {
			t.Errorf("finished daily status = %+v", daily.Status)
		}
		if daily.Status.Answer != answer {
			t.Errorf("recap answer = %q, want %q", daily.Status.Answer, answer)
		}
	})
}

func TestWordleDailyRolloverForfeit(t *testing.T) {
	a := newWordleTestAPI(t)
	token, _ := registerAndLogin(t, a, "forgetful")
	day0 := getDaily(t, a, token).Challenge.ID

	// Leave the launch day half-played.
	day0Answer, _ := wordle.DailyWord(0)
	if rec := postGuess(a, token, day0, wrongWord(day0Answer)); rec.Code != http.StatusOK {
		t.Fatalf("day-0 guess: %d %s", rec.Code, rec.Body)
	}

	// The day rolls over.
	a.now = func() time.Time { return frozen.Add(24 * time.Hour) }

	// Touching the daily endpoint sweeps the stale row: day 1 is fresh,
	// and the abandoned day-0 attempt is durably forfeited.
	body := getDaily(t, a, token)
	if body.Challenge.ID != "wordle:2026-12-23" {
		t.Fatalf("day-1 id = %q", body.Challenge.ID)
	}

	// Guessing at the expired challenge is refused — one sitting per day.
	rec := postGuess(a, token, day0, wrongWord(day0Answer))
	if rec.Code != http.StatusGone {
		t.Errorf("expired daily guess: %d, want 410", rec.Code)
	}

	// Stats see the forfeit: one finished daily, zero wins.
	rec = doAuthed(a, http.MethodGet, "/api/stats/wordle", token, "")
	var stats struct {
		Daily struct {
			Played int `json:"played"`
			Wins   int `json:"winRate"`
		} `json:"daily"`
	}
	json.Unmarshal(rec.Body.Bytes(), &stats)
	if stats.Daily.Played != 1 {
		t.Errorf("played = %d, want 1 (forfeit finalized)", stats.Daily.Played)
	}
}

func TestWordlePracticeFlow(t *testing.T) {
	a := newWordleTestAPI(t)
	token, uid := registerAndLogin(t, a, "practicer")

	// Issue a batch (the client cache top-up, WORDLE_SPEC §5.2).
	rec := doAuthed(a, http.MethodGet, "/api/games/wordle/challenge?count=3", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("challenge batch: %d %s", rec.Code, rec.Body)
	}
	var batch struct {
		Challenges []struct {
			ID      string    `json:"id"`
			Expires time.Time `json:"expires"`
		} `json:"challenges"`
	}
	json.Unmarshal(rec.Body.Bytes(), &batch)
	if len(batch.Challenges) != 3 {
		t.Fatalf("got %d challenges, want 3", len(batch.Challenges))
	}
	for _, ch := range batch.Challenges {
		if !strings.HasPrefix(ch.ID, "wordle:practice:") {
			t.Errorf("challenge id %q is not a practice id", ch.ID)
		}
	}

	// The test derives the secret the only way the server can — by
	// verifying its own signature — proving the word never crosses the wire.
	id := batch.Challenges[0].ID
	pos, ok := wordle.ParsePractice(testJWTSecret, id, uid, frozen)
	if !ok {
		t.Fatal("test could not parse its own practice id")
	}
	answer, _ := wordle.AnswerAt(pos)

	t.Run("play to a win", func(t *testing.T) {
		rec := postGuess(a, token, id, "crane") // wrong but real
		if rec.Code != http.StatusOK {
			t.Fatalf("practice guess: %d %s", rec.Code, rec.Body)
		}
		rec = postGuess(a, token, id, answer)
		var body guessBody
		json.Unmarshal(rec.Body.Bytes(), &body)
		if !body.Done || !body.Won || body.Score == nil || *body.Score != 2 {
			t.Errorf("practice win = %+v", body)
		}
	})

	t.Run("finished practice is 409", func(t *testing.T) {
		if rec := postGuess(a, token, id, answer); rec.Code != http.StatusConflict {
			t.Errorf("replay: %d, want 409", rec.Code)
		}
	})

	t.Run("tampered id is a uniform 404", func(t *testing.T) {
		tampered := strings.Replace(id, ":0:", ":1:", 1) // pos digit swap
		if tampered == id {
			t.Skip("position has no swappable digit")
		}
		if rec := postGuess(a, token, tampered, "crane"); rec.Code != http.StatusNotFound {
			t.Errorf("tampered id: %d, want 404", rec.Code)
		}
	})

	t.Run("another user's id is 404", func(t *testing.T) {
		otherToken, _ := registerAndLogin(t, a, "intruder")
		if rec := postGuess(a, otherToken, id, "crane"); rec.Code != http.StatusNotFound {
			t.Errorf("cross-user id: %d, want 404", rec.Code)
		}
	})

	t.Run("expired id is 404", func(t *testing.T) {
		old := wordle.SignPractice(testJWTSecret, pos, uid, frozen.Add(-8*24*time.Hour))
		if rec := postGuess(a, token, old, "crane"); rec.Code != http.StatusNotFound {
			t.Errorf("expired id: %d, want 404", rec.Code)
		}
	})

	t.Run("played position is never re-issued", func(t *testing.T) {
		for i := 0; i < 10; i++ {
			rec := doAuthed(a, http.MethodGet, "/api/games/wordle/challenge", token, "")
			var one struct {
				Challenges []struct {
					ID string `json:"id"`
				} `json:"challenges"`
			}
			json.Unmarshal(rec.Body.Bytes(), &one)
			for _, ch := range one.Challenges {
				p, ok := wordle.ParsePractice(testJWTSecret, ch.ID, uid, frozen)
				if !ok {
					t.Fatal("issued id failed to parse")
				}
				if p == pos {
					t.Fatalf("re-issued played position %d", pos)
				}
			}
		}
	})
}

func TestWordleStatsSeparatesModes(t *testing.T) {
	a := newWordleTestAPI(t)
	token, _ := registerAndLogin(t, a, "statistician")

	// A won daily and a lost practice game.
	dayID := getDaily(t, a, token).Challenge.ID
	answer, _ := wordle.DailyWord(0)
	if rec := postGuess(a, token, dayID, answer); rec.Code != http.StatusOK {
		t.Fatalf("daily win: %d %s", rec.Code, rec.Body)
	}

	rec := doAuthed(a, http.MethodGet, "/api/games/wordle/challenge", token, "")
	var batch struct {
		Challenges []struct {
			ID string `json:"id"`
		} `json:"challenges"`
	}
	json.Unmarshal(rec.Body.Bytes(), &batch)
	practiceID := batch.Challenges[0].ID

	// Lose the practice game in six wrong guesses.
	practiceAnswer, _ := wordle.AnswerAt(func() int {
		p, _ := wordle.PracticePosition(practiceID)
		return p
	}())
	for i := 0; i < 6; i++ {
		if rec := postGuess(a, token, practiceID, wrongWord(practiceAnswer)); rec.Code != http.StatusOK {
			t.Fatalf("practice guess %d: %d %s", i, rec.Code, rec.Body)
		}
	}

	rec = doAuthed(a, http.MethodGet, "/api/stats/wordle", token, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("stats: %d %s", rec.Code, rec.Body)
	}
	var stats struct {
		Daily struct {
			Played        int     `json:"played"`
			WinRate       float64 `json:"winRate"`
			CurrentStreak int     `json:"currentStreak"`
			MaxStreak     int     `json:"maxStreak"`
			Distribution  []int64 `json:"distribution"`
		} `json:"daily"`
		Practice struct {
			Played  int     `json:"played"`
			WinRate float64 `json:"winRate"`
		} `json:"practice"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &stats); err != nil {
		t.Fatal(err)
	}

	if stats.Daily.Played != 1 || stats.Daily.WinRate != 100 {
		t.Errorf("daily block = %+v, want 1 played at 100%%", stats.Daily)
	}
	if stats.Daily.CurrentStreak != 1 || stats.Daily.MaxStreak != 1 {
		t.Errorf("streaks = (%d, %d), want (1, 1)", stats.Daily.CurrentStreak, stats.Daily.MaxStreak)
	}
	if len(stats.Daily.Distribution) != 6 || stats.Daily.Distribution[0] != 1 {
		t.Errorf("distribution = %v, want a single 1-guess win", stats.Daily.Distribution)
	}
	if stats.Practice.Played != 1 || stats.Practice.WinRate != 0 {
		t.Errorf("practice block = %+v, want 1 played at 0%%", stats.Practice)
	}
}

func TestWordleGuessRateLimit(t *testing.T) {
	a := newWordleTestAPI(t)
	token, _ := registerAndLogin(t, a, "speedy")
	id := getDaily(t, a, token).Challenge.ID

	// The 31st guess inside one minute is refused. Invalid guesses count
	// as requests against the limiter too.
	for i := 0; i < guessRateMax; i++ {
		rec := postGuess(a, token, id, "zzzzz")
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("guess %d: unexpected %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := postGuess(a, token, id, "crane")
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("guess %d: %d, want 429", guessRateMax+1, rec.Code)
	}

	// A minute later the window has slid.
	a.now = func() time.Time { return frozen.Add(2 * time.Minute) }
	rec = postGuess(a, token, id, "crane")
	if rec.Code != http.StatusOK {
		t.Errorf("after the window: %d, want 200", rec.Code)
	}
}

// wrongWord returns a guaranteed-allowed, guaranteed-wrong guess for the
// given answer. (Do not hardcode words like "humph" here: interjections
// are exactly the class WordNet does not carry — the spec's §2.6 known
// tradeoff — so a fixed probe word is a test bug waiting to happen.)
func wrongWord(answer string) string {
	for pos := 0; pos < wordle.AnswerCount(); pos++ {
		if w, ok := wordle.AnswerAt(pos); ok && w != answer {
			return w
		}
	}
	panic("no distinct answer found")
}

func patternOf(rec *httptest.ResponseRecorder) []int {
	var body guessBody
	json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Pattern
}

func samePattern(a []int, b [5]int) bool {
	if len(a) != 5 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

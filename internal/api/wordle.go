package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gray509/puzzy/internal/games/wordle"
	"github.com/gray509/puzzy/internal/httpx"
	"github.com/gray509/puzzy/internal/sql/sqlite"
	sqlitegen "github.com/gray509/puzzy/internal/sql/sqlite/gen"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Every binary speaks Prometheus from its first commit (TECH_SPEC §8).
// Counter labels double as a free health check: a spike in
// result="invalid" usually means an allowed.txt regression, not suddenly
// worse players (WORDLE_SPEC §11).
var (
	wordleGuessesTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "puzzy_wordle_guesses_total",
		Help: "Wordle guesses by outcome: invalid|accepted|win|loss.",
	}, []string{"result"})
	wordlePracticeIssuedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "puzzy_wordle_practice_issued_total",
		Help: "Practice challenges issued.",
	})
	wordleDailyServedTotal = promauto.NewCounter(prometheus.CounterOpts{
		Name: "puzzy_wordle_daily_served_total",
		Help: "Daily challenge states served.",
	})
)

const (
	modeDaily    = "daily"
	modePractice = "practice"

	guessRateMax    = 30          // per user per window (WORDLE_SPEC §6, step 8)
	guessRateWindow = time.Minute //
	exclusionLimit  = 200         // recent rows scanned for practice exclusion
	maxBatch        = 5           // practice cache top-up size (WORDLE_SPEC §5.2)
)

type wordleChallengeJSON struct {
	ID      string    `json:"id"`
	Expires time.Time `json:"expires"`
}

type wordleStatusJSON struct {
	State    string   `json:"state"` // none | in_progress | finished
	Guesses  []string `json:"guesses,omitempty"`
	Patterns [][]int  `json:"patterns,omitempty"`
	Won      *bool    `json:"won,omitempty"`    // set when finished
	Score    *int64   `json:"score,omitempty"`  // set when finished
	Answer   string   `json:"answer,omitempty"` // recap; only after finalize
}

func nullStr(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func emptyGuesses() []string { return []string{} }
func emptyPatterns() [][]int { return [][]int{} }

// WordleDaily answers GET /api/games/wordle/daily: the day's descriptor
// plus enough of the caller's own state to restore the whole board in
// one round-trip (WORDLE_SPEC §9).
func (a *API) WordleDaily(w http.ResponseWriter, r *http.Request) {
	uid := userIDFrom(r.Context())
	now := a.now()
	id := wordle.ChallengeID(now)

	// Lazy forfeit first (WORDLE_SPEC §6, step 3): stale in-progress
	// dailies are finalized as lost before today's state is reported, so
	// stats and streaks never see a half-open day.
	if err := a.finalizeStaleDailies(r.Context(), uid, id, now); err != nil {
		httpx.InternalError(w, "finalize stale dailies", err)
		return
	}

	resp := struct {
		Ok        bool                `json:"ok"`
		Challenge wordleChallengeJSON `json:"challenge"`
		Status    wordleStatusJSON    `json:"status"`
	}{
		Ok: true,
		Challenge: wordleChallengeJSON{
			ID:      id,
			Expires: wordle.NextMidnightUTC(now),
		},
		Status: wordleStatusJSON{State: "none"},
	}

	row, err := a.q.GetGameResult(r.Context(), sqlitegen.GetGameResultParams{
		UserID: uid.String(), GameSlug: wordle.Slug, ChallengeID: id,
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// fresh day for this player — status stays "none"
	case err != nil:
		httpx.InternalError(w, "load daily result", err)
		return
	default:
		state, err := wordle.UnmarshalState(row.Detail)
		if err != nil {
			httpx.InternalError(w, "unmarshal daily detail", err)
			return
		}
		resp.Status = statusFromState(state)
	}

	wordleDailyServedTotal.Inc()
	httpx.RespondWithJSON(w, http.StatusOK, resp)
}

func statusFromState(s wordle.State) wordleStatusJSON {
	guesses := s.Guesses
	if guesses == nil {
		guesses = emptyGuesses()
	}
	patterns := s.Patterns
	if patterns == nil {
		patterns = emptyPatterns()
	}
	st := wordleStatusJSON{State: "in_progress", Guesses: guesses, Patterns: patterns}
	if s.Finished() {
		st.State = "finished"
		won := s.Won()
		score := int64(s.Score())
		st.Won = &won
		st.Score = &score
		st.Answer = s.Answer
	}
	return st
}

type wordleGuessRequest struct {
	ChallengeID string `json:"challengeId"`
	Guess       string `json:"guess"`
}

// WordleGuess answers POST /api/games/wordle/guess — gameplay and
// submission in one path (WORDLE_SPEC §6). The client supplies only a
// guess; count, duration, outcome, and state all live server-side.
func (a *API) WordleGuess(w http.ResponseWriter, r *http.Request) {
	uid := userIDFrom(r.Context())
	now := a.now()

	if !a.rl.Allow(uid.String(), now, guessRateMax, guessRateWindow) {
		httpx.RespondWithError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var params wordleGuessRequest
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		httpx.RespondWithError(w, http.StatusBadRequest, "request body must be valid JSON")
		return
	}
	guess := strings.ToLower(strings.TrimSpace(params.Guess))

	// --- resolve the challenge to its secret ----------------------------
	// The answer never leaves this function (WORDLE_SPEC §6).
	var answer, mode string
	if _, isDaily := wordle.ParseDailyChallengeID(params.ChallengeID); isDaily {
		todayID := wordle.ChallengeID(now)
		switch params.ChallengeID {
		case todayID:
			aw, ok := wordle.DailyWord(wordle.DayIndex(now))
			if !ok {
				httpx.RespondWithError(w, http.StatusNotFound, "the daily is not live yet")
				return
			}
			answer, mode = aw, modeDaily
		default:
			// A well-formed daily id that isn't today is in the past or the
			// future. Past: the one-sitting rule forfeits any stale attempt
			// and the guess is refused (WORDLE_SPEC §6, step 3). Future: no
			// such challenge was ever issued.
			if params.ChallengeID < todayID {
				if err := a.finalizeStaleDailies(r.Context(), uid, todayID, now); err != nil {
					httpx.InternalError(w, "finalize stale dailies", err)
					return
				}
				httpx.RespondWithError(w, http.StatusGone, "challenge expired: the day has rolled over")
				return
			}
			httpx.RespondWithError(w, http.StatusBadRequest, "challenge id is not valid for today")
			return
		}
	} else {
		pos, ok := wordle.ParsePractice(a.jwtSecret, params.ChallengeID, uid.String(), now)
		if !ok {
			// Uniform 404: the failure reason (expired? tampered? someone
			// else's?) is not the client's business (WORDLE_SPEC §5.1).
			httpx.RespondWithError(w, http.StatusNotFound, "challenge not found")
			return
		}
		aw, ok := wordle.AnswerAt(pos)
		if !ok {
			httpx.RespondWithError(w, http.StatusNotFound, "challenge not found")
			return
		}
		answer, mode = aw, modePractice
	}

	// --- load or create the in-progress row ------------------------------
	var detail, createdAt string
	row, err := a.q.GetGameResult(r.Context(), sqlitegen.GetGameResultParams{
		UserID: uid.String(), GameSlug: wordle.Slug, ChallengeID: params.ChallengeID,
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// First activity on this challenge: an abandoned practice game
		// leaves zero rows precisely because nothing is written until now
		// (WORDLE_SPEC §5.1).
		fresh := wordle.NewState()
		created, cerr := a.q.CreateGameResult(r.Context(), sqlitegen.CreateGameResultParams{
			UserID:      uid.String(),
			GameSlug:    wordle.Slug,
			ChallengeID: params.ChallengeID,
			Mode:        mode,
			Detail:      nullStr(fresh.Marshal()),
		})
		if cerr != nil {
			if !sqlite.IsUniqueViolation(cerr) {
				httpx.InternalError(w, "create game result", cerr)
				return
			}
			// Lost an insert race with a concurrent guess on the same
			// challenge: resume from the winner's row.
			row, err = a.q.GetGameResult(r.Context(), sqlitegen.GetGameResultParams{
				UserID: uid.String(), GameSlug: wordle.Slug, ChallengeID: params.ChallengeID,
			})
			if err != nil {
				httpx.InternalError(w, "reload game result", err)
				return
			}
			detail, createdAt = row.Detail, row.CreatedAt
		} else {
			detail, createdAt = created.Detail, created.CreatedAt
		}
	case err != nil:
		httpx.InternalError(w, "load game result", err)
		return
	default:
		detail, createdAt = row.Detail, row.CreatedAt
	}

	state, err := wordle.UnmarshalState(detail)
	if err != nil {
		httpx.InternalError(w, "unmarshal game detail", err)
		return
	}
	if state.Finished() {
		// The UNIQUE key makes the whole attempt idempotent — resubmitting
		// a finished challenge can never double-count (WORDLE_SPEC §6,
		// step 7).
		httpx.RespondWithError(w, http.StatusConflict, "challenge already finished")
		return
	}

	// --- validate the guess: invalid words never consume a slot ----------
	if len(guess) != 5 || !wordle.Allowed(guess) {
		wordleGuessesTotal.WithLabelValues("invalid").Inc()
		httpx.RespondWithError(w, http.StatusUnprocessableEntity, "not a valid word")
		return
	}

	pattern := state.ApplyGuess(guess, answer)
	done := state.Finished()

	if done {
		// duration_ms is measured server-side: finalize time minus the
		// first-guess row's created_at (WORDLE_SPEC §6).
		var duration int64
		if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
			if d := now.Sub(t).Milliseconds(); d > 0 {
				duration = d
			}
		}
		if _, err := a.q.FinalizeGameResult(r.Context(), sqlitegen.FinalizeGameResultParams{
			Won:         boolToInt64(state.Won()),
			Score:       int64(state.Score()),
			DurationMs:  duration,
			Detail:      nullStr(state.Marshal()),
			UserID:      uid.String(),
			GameSlug:    wordle.Slug,
			ChallengeID: params.ChallengeID,
		}); err != nil {
			httpx.InternalError(w, "finalize game result", err)
			return
		}
		result := "loss"
		if state.Won() {
			result = "win"
		}
		wordleGuessesTotal.WithLabelValues(result).Inc()
	} else {
		// Compare-and-swap on the previous detail: two concurrent guesses
		// cannot both append — the loser affects zero rows and gets a 409.
		n, err := a.q.UpdateGameResultDetail(r.Context(), sqlitegen.UpdateGameResultDetailParams{
			Detail:      nullStr(state.Marshal()),
			UserID:      uid.String(),
			GameSlug:    wordle.Slug,
			ChallengeID: params.ChallengeID,
			Detail_2:    nullStr(detail),
		})
		if err != nil {
			httpx.InternalError(w, "update game detail", err)
			return
		}
		if n == 0 {
			httpx.RespondWithError(w, http.StatusConflict, "board moved on: reload the challenge")
			return
		}
		wordleGuessesTotal.WithLabelValues("accepted").Inc()
	}

	resp := struct {
		Ok         bool   `json:"ok"`
		Pattern    []int  `json:"pattern"`
		GuessIndex int    `json:"guessIndex"`
		Done       bool   `json:"done"`
		Won        bool   `json:"won"`
		Score      *int64 `json:"score,omitempty"`
	}{
		Ok:         true,
		Pattern:    pattern,
		GuessIndex: len(state.Guesses) - 1,
		Done:       done,
		Won:        state.Won(),
	}
	if done {
		score := int64(state.Score())
		resp.Score = &score
	}
	httpx.RespondWithJSON(w, http.StatusOK, resp)
}

// WordleChallenge answers GET /api/games/wordle/challenge?count=N: a
// batch of freshly signed practice challenges for the client's cache
// (WORDLE_SPEC §5.2). The client never receives words, only opaque ids.
func (a *API) WordleChallenge(w http.ResponseWriter, r *http.Request) {
	uid := userIDFrom(r.Context())
	now := a.now()

	count := 1
	if s := r.URL.Query().Get("count"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxBatch {
			httpx.RespondWithError(w, http.StatusBadRequest, "count must be between 1 and "+strconv.Itoa(maxBatch))
			return
		}
		count = n
	}

	// Exclusion: positions the user already holds rows for, parsed out of
	// recent practice ids. Keeps practice fresh, and guarantees a cached
	// challenge can never resolve to an already-played word.
	recent, err := a.q.ListRecentGameResults(r.Context(), sqlitegen.ListRecentGameResultsParams{
		UserID: uid.String(), GameSlug: wordle.Slug, Limit: exclusionLimit,
	})
	if err != nil {
		httpx.InternalError(w, "list recent results", err)
		return
	}
	excluded := make(map[int]bool, len(recent))
	for _, row := range recent {
		if pos, ok := wordle.PracticePosition(row.ChallengeID); ok {
			excluded[pos] = true
		}
	}

	pool := make([]int, 0, wordle.AnswerCount())
	for pos := 0; pos < wordle.AnswerCount(); pos++ {
		if !excluded[pos] {
			pool = append(pool, pos)
		}
	}
	// A player who has somehow touched every answer within the recent
	// window falls back to the full range: freshness is best-effort, and
	// a replayed challenge fails safe via 409 already_finished.
	if len(pool) == 0 {
		pool = pool[:0]
		for pos := 0; pos < wordle.AnswerCount(); pos++ {
			pool = append(pool, pos)
		}
	}

	chosen := make([]int, 0, count)
	for len(chosen) < count && len(pool) > 0 {
		i := rand.Intn(len(pool))
		chosen = append(chosen, pool[i])
		pool[i] = pool[len(pool)-1]
		pool = pool[:len(pool)-1]
	}

	expires := now.Add(wordle.PracticeTTL).UTC()
	challenges := make([]wordleChallengeJSON, 0, len(chosen))
	for _, pos := range chosen {
		challenges = append(challenges, wordleChallengeJSON{
			ID:      wordle.SignPractice(a.jwtSecret, pos, uid.String(), now),
			Expires: expires,
		})
	}
	wordlePracticeIssuedTotal.Add(float64(len(challenges)))

	httpx.RespondWithJSON(w, http.StatusOK, struct {
		Ok         bool                  `json:"ok"`
		Challenges []wordleChallengeJSON `json:"challenges"`
	}{Ok: true, Challenges: challenges})
}

type wordleLastPlayJSON struct {
	ChallengeID string `json:"challengeId"`
	Won         bool   `json:"won"`
	Score       int64  `json:"score"`
}

// WordleStats answers GET /api/stats/wordle: a daily block (streaks,
// distribution, last 30) and a separate practice block that never
// touches the daily numbers (WORDLE_SPEC §7).
func (a *API) WordleStats(w http.ResponseWriter, r *http.Request) {
	uid := userIDFrom(r.Context())
	now := a.now()

	dailyRows, err := a.q.ListGameResultsByMode(r.Context(), sqlitegen.ListGameResultsByModeParams{
		UserID: uid.String(), GameSlug: wordle.Slug, Mode: modeDaily,
	})
	if err != nil {
		httpx.InternalError(w, "list daily results", err)
		return
	}
	practiceRows, err := a.q.ListGameResultsByMode(r.Context(), sqlitegen.ListGameResultsByModeParams{
		UserID: uid.String(), GameSlug: wordle.Slug, Mode: modePractice,
	})
	if err != nil {
		httpx.InternalError(w, "list practice results", err)
		return
	}

	// In-flight rows (today's unfinished daily, abandoned practice games)
	// are not "played" — stats count finished games only.
	var daily []wordle.DailyResult
	var lastPlays []wordleLastPlayJSON
	var distribution [6]int64
	played, wins := 0, 0
	for _, row := range dailyRows {
		state, err := wordle.UnmarshalState(row.Detail)
		if err != nil || !state.Finished() {
			continue
		}
		played++
		won := row.Won != 0
		daily = append(daily, wordle.DailyResult{ChallengeID: row.ChallengeID, Won: won})
		lastPlays = append(lastPlays, wordleLastPlayJSON{
			ChallengeID: row.ChallengeID, Won: won, Score: row.Score,
		})
		if won {
			wins++
			if row.Score >= 1 && row.Score <= 6 {
				distribution[row.Score-1]++
			}
		}
	}
	current, maxStreak := wordle.Streaks(daily, now)

	pPlayed, pWins := 0, 0
	for _, row := range practiceRows {
		state, err := wordle.UnmarshalState(row.Detail)
		if err != nil || !state.Finished() {
			continue
		}
		pPlayed++
		if row.Won != 0 {
			pWins++
		}
	}

	// lastPlays is challenge_id-ordered (chronological); the feed wants
	// newest first.
	tail := lastPlays
	if len(tail) > 30 {
		tail = tail[len(tail)-30:]
	}
	feed := make([]wordleLastPlayJSON, 0, len(tail))
	for i := len(tail) - 1; i >= 0; i-- {
		feed = append(feed, tail[i])
	}

	httpx.RespondWithJSON(w, http.StatusOK, struct {
		Ok    bool `json:"ok"`
		Daily struct {
			Played        int                  `json:"played"`
			WinRate       float64              `json:"winRate"` // percent, 0-100
			CurrentStreak int                  `json:"currentStreak"`
			MaxStreak     int                  `json:"maxStreak"`
			Distribution  []int64              `json:"distribution"` // element i = wins with i+1 guesses
			Last30        []wordleLastPlayJSON `json:"last30"`
		} `json:"daily"`
		Practice struct {
			Played  int     `json:"played"`
			WinRate float64 `json:"winRate"`
		} `json:"practice"`
	}{
		Ok: true,
		Daily: struct {
			Played        int                  `json:"played"`
			WinRate       float64              `json:"winRate"`
			CurrentStreak int                  `json:"currentStreak"`
			MaxStreak     int                  `json:"maxStreak"`
			Distribution  []int64              `json:"distribution"`
			Last30        []wordleLastPlayJSON `json:"last30"`
		}{
			Played:        played,
			WinRate:       percent(wins, played),
			CurrentStreak: current,
			MaxStreak:     maxStreak,
			Distribution:  distribution[:],
			Last30:        feed,
		},
		Practice: struct {
			Played  int     `json:"played"`
			WinRate float64 `json:"winRate"`
		}{
			Played:  pPlayed,
			WinRate: percent(pWins, pPlayed),
		},
	})
}

func percent(wins, played int) float64 {
	if played == 0 {
		return 0
	}
	return float64(wins) / float64(played) * 100
}

func boolToInt64(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// finalizeStaleDailies implements the one-sitting rule's cleanup half
// (WORDLE_SPEC §6, step 3): any in-progress daily from a day that has
// rolled over is lazily finalized as lost, so stats never see a
// half-open day and the forfeit is durable.
func (a *API) finalizeStaleDailies(ctx context.Context, uid uuid.UUID, todayID string, now time.Time) error {
	rows, err := a.q.ListStaleDailyResults(ctx, sqlitegen.ListStaleDailyResultsParams{
		UserID: uid.String(), GameSlug: wordle.Slug, ChallengeID: todayID,
	})
	if err != nil {
		return err
	}
	for _, row := range rows {
		state, err := wordle.UnmarshalState(row.Detail)
		if err != nil {
			// Unparseable detail: resolve the row as a plain forfeit
			// rather than leaving it half-open forever.
			state = wordle.NewState()
		}
		if state.Finished() {
			continue
		}
		state.Forfeit()
		// Record the derivable answer so the recap screen can show what
		// the abandoned attempt was up against (the game is over; the
		// secret no longer needs protecting).
		if day, ok := wordle.ParseDailyChallengeID(row.ChallengeID); ok {
			if aw, ok := wordle.DailyWord(wordle.DayIndex(day)); ok {
				state.Answer = aw
			}
		}
		var duration int64
		if t, err := time.Parse(time.RFC3339, row.CreatedAt); err == nil {
			if d := now.Sub(t).Milliseconds(); d > 0 {
				duration = d
			}
		}
		if _, err := a.q.FinalizeGameResult(ctx, sqlitegen.FinalizeGameResultParams{
			Won:         0,
			Score:       7,
			DurationMs:  duration,
			Detail:      nullStr(state.Marshal()),
			UserID:      uid.String(),
			GameSlug:    wordle.Slug,
			ChallengeID: row.ChallengeID,
		}); err != nil {
			return err
		}
	}
	return nil
}

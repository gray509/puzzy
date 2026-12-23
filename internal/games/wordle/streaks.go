package wordle

import "time"

// DailyResult is one finished daily row for streak computation.
type DailyResult struct {
	ChallengeID string
	Won         bool
}

// Streaks computes the current and maximum consecutive-UTC-day win
// streaks (WORDLE_SPEC §7). results must be ordered by ChallengeID
// ascending (lexicographic == chronological for daily ids) and contain
// only finished rows — an unfinished day counts as not-yet-played, and
// the caller filters those out.
//
// Semantics: a lost or skipped day breaks the run. The current streak is
// only "live" if the most recent played day is today or yesterday (UTC) —
// a streak untouched for two days has already lapsed, and losing today
// zeroes it immediately.
func Streaks(results []DailyResult, today time.Time) (current, maxStreak int) {
	run := 0
	var prevDay, lastDay time.Time

	for _, r := range results {
		day, ok := ParseDailyChallengeID(r.ChallengeID)
		if !ok {
			continue
		}
		switch {
		case !r.Won:
			run = 0
		case prevDay.IsZero() || day.Sub(prevDay) != 24*time.Hour:
			run = 1 // first win, or a skipped day in between
		default:
			// A win on the day after a loss also lands here with run == 0,
			// so the streak correctly restarts at 1.
			run++
		}
		if run > maxStreak {
			maxStreak = run
		}
		prevDay = day
		lastDay = day
	}

	if lastDay.IsZero() {
		return 0, maxStreak
	}
	u := today.UTC()
	todayMidnight := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	if age := todayMidnight.Sub(lastDay); age == 0 || age == 24*time.Hour {
		current = run
	}
	return current, maxStreak
}

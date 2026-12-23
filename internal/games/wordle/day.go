package wordle

import (
	"strings"
	"time"
)

// epoch is the UTC date daily #1 goes live (WORDLE_SPEC §4.1). It is
// immutable after launch: changing it remaps every past day, and past
// results are keyed by the date inside challenge IDs.
var epoch = time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

// DayIndex converts a moment in time to the daily's position in the
// schedule: whole days since epoch (WORDLE_SPEC §4.1). The only place
// the UTC day policy exists, so revisiting it stays a one-line change.
func DayIndex(t time.Time) int {
	u := t.UTC()
	day := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	return int(day.Sub(epoch) / (24 * time.Hour))
}

// ChallengeID returns the daily challenge id for the moment's UTC day,
// "wordle:YYYY-MM-DD" (WORDLE_SPEC §4.1).
func ChallengeID(t time.Time) string {
	return "wordle:" + t.UTC().Format("2006-01-02")
}

// NextMidnightUTC returns the moment the current UTC day rolls over —
// the daily challenge's expiry (WORDLE_SPEC §4.1).
func NextMidnightUTC(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, 1)
}

// ParseDailyChallengeID extracts the UTC date from a daily challenge id.
// Lexicographic order of well-formed ids equals chronological order,
// which the stats and stale-sweep queries rely on.
func ParseDailyChallengeID(id string) (time.Time, bool) {
	rest, ok := strings.CutPrefix(id, "wordle:")
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", rest)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

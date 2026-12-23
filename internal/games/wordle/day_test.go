package wordle

import (
	"testing"
	"time"
)

func TestDayIndex(t *testing.T) {
	epoch := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)

	if got := DayIndex(epoch.Add(12 * time.Hour)); got != 0 {
		t.Errorf("launch-day noon: DayIndex = %d, want 0", got)
	}
	if got := DayIndex(epoch.Add(24 * time.Hour)); got != 1 {
		t.Errorf("next day: DayIndex = %d, want 1", got)
	}

	// Rollover at exactly midnight: the last second belongs to the old
	// day, the first second to the new one (WORDLE_SPEC §4.1).
	lastSecond := time.Date(2026, 12, 22, 23, 59, 59, 0, time.UTC)
	if got := DayIndex(lastSecond); got != 0 {
		t.Errorf("23:59:59 UTC: DayIndex = %d, want 0", got)
	}
	midnight := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	if got := DayIndex(midnight); got != 1 {
		t.Errorf("00:00:00 UTC: DayIndex = %d, want 1", got)
	}

	// The policy is one canonical UTC day for everyone: 01:00 in Tokyo
	// is still the previous UTC day.
	tokyo := time.Date(2026, 12, 23, 1, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	if got := DayIndex(tokyo); got != 0 {
		t.Errorf("Tokyo 01:00: DayIndex = %d, want 0 (UTC canonical)", got)
	}

	// Before the epoch the daily does not exist yet.
	if got := DayIndex(epoch.Add(-time.Second)); got != -1 {
		t.Errorf("pre-launch: DayIndex = %d, want -1", got)
	}
}

func TestChallengeIDAndParse(t *testing.T) {
	now := time.Date(2026, 12, 22, 15, 30, 0, 0, time.UTC)
	id := ChallengeID(now)
	if id != "wordle:2026-12-22" {
		t.Errorf("ChallengeID = %q", id)
	}
	parsed, ok := ParseDailyChallengeID(id)
	if !ok || !parsed.Equal(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("ParseDailyChallengeID(%q) = %v, %v", id, parsed, ok)
	}

	// Lexicographic order equals chronological order — the stats and
	// stale-sweep queries rely on it.
	if !("wordle:2026-12-22" < "wordle:2026-12-23") {
		t.Error("daily ids do not sort chronologically")
	}

	for _, bad := range []string{"bogus", "wordle:2026-13-99", "wordle:practice:1:1700000000:abababababababab"} {
		if _, ok := ParseDailyChallengeID(bad); ok {
			t.Errorf("ParseDailyChallengeID(%q) accepted a non-daily id", bad)
		}
	}
}

func TestNextMidnightUTC(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 59, 59, 0, time.UTC)
	want := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	if got := NextMidnightUTC(now); !got.Equal(want) {
		t.Errorf("NextMidnightUTC = %v, want %v", got, want)
	}
}

func TestDailyWordDeterministic(t *testing.T) {
	w0, ok := DailyWord(0)
	if !ok {
		t.Fatal("DailyWord(0) not ok")
	}
	if again, _ := DailyWord(0); again != w0 {
		t.Errorf("DailyWord(0) is not deterministic: %q vs %q", again, w0)
	}
	// Wrap: past the end of the schedule the order repeats (WORDLE_SPEC §4.2).
	if n := AnswerCount(); n > 0 {
		if wrapped, ok := DailyWord(n); !ok || wrapped != w0 {
			t.Errorf("DailyWord(%d) = %q, %v — wrap must repeat the schedule", n, wrapped, ok)
		}
	}
	if _, ok := DailyWord(-1); ok {
		t.Error("DailyWord(-1) must not exist before launch")
	}
}

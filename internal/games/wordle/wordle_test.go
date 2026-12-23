package wordle

import (
	"reflect"
	"testing"
	"time"
)

func TestStateApplyGuess(t *testing.T) {
	t.Run("win on first guess", func(t *testing.T) {
		s := NewState()
		p := s.ApplyGuess("crane", "crane")
		if !reflect.DeepEqual(p, []int{2, 2, 2, 2, 2}) {
			t.Errorf("pattern = %v", p)
		}
		if !s.Finished() || !s.Won() {
			t.Errorf("status = %q", s.Status)
		}
		if s.Score() != 1 {
			t.Errorf("score = %d, want 1", s.Score())
		}
		if s.Answer != "crane" {
			t.Errorf("answer recorded = %q", s.Answer)
		}
	})

	t.Run("loss on the sixth miss only", func(t *testing.T) {
		s := NewState()
		for i := 0; i < 5; i++ {
			s.ApplyGuess("humph", "crane")
			if s.Finished() {
				t.Fatalf("finished after %d guesses", i+1)
			}
		}
		s.ApplyGuess("humph", "crane")
		if s.Status != StatusLost {
			t.Errorf("status = %q, want lost", s.Status)
		}
		if s.Score() != 7 {
			t.Errorf("score = %d, want 7 (loss sentinel)", s.Score())
		}
		if s.Answer != "crane" {
			t.Errorf("answer recorded = %q", s.Answer)
		}
	})

	t.Run("marshal round trip", func(t *testing.T) {
		s := NewState()
		s.ApplyGuess("sleet", "stone")
		s.ApplyGuess("stone", "stone")
		got, err := UnmarshalState(s.Marshal())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, s) {
			t.Errorf("round trip: got %+v, want %+v", got, s)
		}
	})

	t.Run("forfeit", func(t *testing.T) {
		s := NewState()
		s.ApplyGuess("crane", "stone")
		s.Forfeit()
		if s.Status != StatusLost || s.Won() {
			t.Errorf("status = %q, want lost", s.Status)
		}
	})
}

func TestStreaks(t *testing.T) {
	epoch := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	mk := func(day int, won bool) DailyResult {
		return DailyResult{ChallengeID: ChallengeID(epoch.AddDate(0, 0, day)), Won: won}
	}

	tests := []struct {
		name    string
		results []DailyResult
		today   int // day index relative to epoch
		current int
		max     int
	}{
		{"no games", nil, 1, 0, 0},
		{"won yesterday and today", []DailyResult{mk(0, true), mk(1, true)}, 1, 2, 2},
		{"yesterday only still live", []DailyResult{mk(0, true)}, 1, 1, 1},
		{"loss today zeroes current", []DailyResult{mk(0, true), mk(1, true), mk(2, false)}, 2, 0, 2},
		{"skipped day breaks the run", []DailyResult{mk(0, true), mk(2, true)}, 2, 1, 1},
		{"streak lapsed two days ago", []DailyResult{mk(0, true), mk(1, true)}, 4, 0, 2},
		{"win after a loss restarts at one", []DailyResult{mk(0, true), mk(1, false), mk(2, true)}, 2, 1, 1},
		{"long run with old best", []DailyResult{
			mk(0, true), mk(1, true), mk(2, true), mk(3, false), mk(4, true), mk(5, true),
		}, 5, 2, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			today := epoch.AddDate(0, 0, tt.today)
			current, maxStreak := Streaks(tt.results, today)
			if current != tt.current || maxStreak != tt.max {
				t.Errorf("Streaks = (%d, %d), want (%d, %d)", current, maxStreak, tt.current, tt.max)
			}
		})
	}
}

func TestBankInvariants(t *testing.T) {
	// mustLoadBank already panics on violations; this test keeps the
	// invariants observable rather than just fatal.
	if n := AnswerCount(); n < 1000 {
		t.Errorf("answer pool = %d, suspiciously small", n)
	}
	w, ok := AnswerAt(0)
	if !ok || !Allowed(w) {
		t.Errorf("AnswerAt(0) = %q, %v — must be an allowed answer", w, ok)
	}
	if _, ok := AnswerAt(AnswerCount()); ok {
		t.Error("AnswerAt(len) must be out of range")
	}
	if _, ok := AnswerAt(-1); ok {
		t.Error("AnswerAt(-1) must be out of range")
	}
	if !Allowed("crane") {
		t.Error("'crane' should be an allowed guess")
	}
	if Allowed("zzzzz") {
		t.Error("'zzzzz' should not be allowed")
	}
	// Daily order deals only answer words; spot-check day 0 resolves.
	if _, ok := DailyWord(0); !ok {
		t.Error("DailyWord(0) must exist")
	}
}

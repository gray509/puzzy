package wordle

import "testing"

// WORDLE_SPEC §6.1: the duplicate-letter tables are the source of truth
// for the two-pass, budget-capped algorithm. 0 gray, 1 yellow, 2 green.
// Every expectation below is hand-verified letter by letter.
func TestPattern(t *testing.T) {
	tests := []struct {
		name   string
		guess  string
		answer string
		want   [5]int
	}{
		{"all green", "crane", "crane", [5]int{2, 2, 2, 2, 2}},
		{"all gray, nothing shared", "humph", "crane", [5]int{0, 0, 0, 0, 0}},
		{"single plain yellow", "crane", "audio", [5]int{0, 0, 1, 0, 0}},
		// The answer's single E is claimed by the first guess E (yellow);
		// the second E gets nothing. The T is unrelated and earns its own
		// yellow. The S is green.
		{"budget cap: one answer e, two guess e's", "sleet", "stone", [5]int{2, 0, 1, 0, 1}},
		// Both answer L's are unclaimed, so both guess L's go yellow.
		{"double answer letter claims both", "llama", "trill", [5]int{1, 1, 0, 0, 0}},
		// The canonical spec case: ERASE holds two E's, but the greens at
		// positions 0 and 4 claim both — so neither middle E earns
		// anything, and the R still gets its yellow.
		{"greens claim every occurrence", "eerie", "erase", [5]int{2, 0, 1, 0, 2}},
	}
	for _, tt := range tests {
		if got := Pattern(tt.guess, tt.answer); got != tt.want {
			t.Errorf("%s: Pattern(%q, %q) = %v, want %v", tt.name, tt.guess, tt.answer, got, tt.want)
		}
	}
}

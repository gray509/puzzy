package wordle

// Pattern computes the green/yellow/gray feedback for a guess against
// the answer (WORDLE_SPEC §6.1). Encoding: 0 gray, 1 yellow, 2 green.
//
// Two passes. Greens first, and they consume the answer's letter budget;
// then yellows, capped by whatever budget remains. The cap is the whole
// trick: against answer ERASE, guess EERIE gets one green (position 0)
// and exactly one yellow — the answer's second E was claimed by the
// green, so the remaining E's fall gray.
func Pattern(guess, answer string) [5]int {
	var out [5]int
	var budget [26]int

	for i := 0; i < 5; i++ {
		if guess[i] == answer[i] {
			out[i] = 2
		} else {
			budget[answer[i]-'a']++
		}
	}
	for i := 0; i < 5; i++ {
		if out[i] == 2 {
			continue
		}
		if b := &budget[guess[i]-'a']; *b > 0 {
			*b--
			out[i] = 1
		}
	}
	return out
}

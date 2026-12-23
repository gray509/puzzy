package wordle

import (
	"bufio"
	"embed"
	"strconv"
	"strings"
)

// The word data is shipped content, not runtime state (WORDLE_SPEC §2.1):
// embedded via go:embed, parsed once at startup, never mutated. freq.txt
// and SOURCES.md stay in the data/ directory (build inputs and
// provenance) but are not embedded — the server never reads them.
//
//go:embed data/allowed.txt data/answers.txt data/daily_order.txt
var dataFS embed.FS

// bank is the process-wide, immutable word store.
var bank = mustLoadBank()

// AnswerCount returns the number of admitted answers.
func AnswerCount() int { return len(bank.answers) }

// AnswerAt returns the answer at a position in answers.txt — the
// position practice challenge IDs sign (WORDLE_SPEC §5.1).
func AnswerAt(pos int) (string, bool) {
	if pos < 0 || pos >= len(bank.answers) {
		return "", false
	}
	return bank.answers[pos], true
}

// Allowed reports whether a word is a valid guess.
func Allowed(word string) bool {
	_, ok := bank.allowed[word]
	return ok
}

// DailyWord returns the word scheduled for dayIndex (positional in
// daily_order.txt; wrap if the schedule is exhausted, WORDLE_SPEC §4.2).
func DailyWord(dayIndex int) (string, bool) {
	if dayIndex < 0 || len(bank.dailyOrder) == 0 {
		return "", false
	}
	return bank.dailyOrder[dayIndex%len(bank.dailyOrder)], true
}

type wordBank struct {
	allowed    map[string]struct{}
	answers    []string // position i = answers.txt line i
	answerSet  map[string]bool
	dailyOrder []string
}

// mustLoadBank parses the committed artifacts. A malformed artifact is a
// build bug, not a runtime condition: the files are committed, tested
// artifacts, so failing fast at startup is the correct behavior.
func mustLoadBank() *wordBank {
	b := &wordBank{
		allowed:   make(map[string]struct{}),
		answerSet: make(map[string]bool),
	}

	for _, w := range mustLines("data/allowed.txt") {
		b.allowed[w] = struct{}{}
	}
	for _, line := range mustLines("data/answers.txt") {
		word, rank, ok := strings.Cut(line, "\t")
		if !ok {
			panic("wordle: answers.txt line missing rank column: " + line)
		}
		if len(word) != 5 || !isLowerAlpha(word) {
			panic("wordle: answers.txt has a non-five-letter word: " + word)
		}
		if _, err := strconv.Atoi(rank); err != nil {
			panic("wordle: answers.txt has a bad rank: " + line)
		}
		b.answers = append(b.answers, word)
		b.answerSet[word] = true
	}
	for _, w := range mustLines("data/daily_order.txt") {
		if !b.answerSet[w] {
			panic("wordle: daily_order.txt deals a non-answer word: " + w)
		}
		b.dailyOrder = append(b.dailyOrder, w)
	}

	// The construction invariant (answers are lemmas, lemmas are allowed,
	// WORDLE_SPEC §2.4) re-checked at load: cheap, and it turns a future
	// artifact regression into a startup failure instead of a live bug.
	for _, a := range b.answers {
		if _, ok := b.allowed[a]; !ok {
			panic("wordle: answer " + a + " is not in allowed.txt")
		}
	}
	return b
}

// mustLines returns the non-empty, trimmed lines of an embedded file.
func mustLines(name string) []string {
	f, err := dataFS.Open(name)
	if err != nil {
		panic("wordle: open embedded " + name + ": " + err.Error())
	}
	defer f.Close()

	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	if err := sc.Err(); err != nil {
		panic("wordle: read embedded " + name + ": " + err.Error())
	}
	return lines
}

func isLowerAlpha(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] < 'a' || w[i] > 'z' {
			return false
		}
	}
	return len(w) > 0
}

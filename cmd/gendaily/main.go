// gendaily deals answer words into daily_order.txt (WORDLE_SPEC §4).
//
// The schedule is a committed, positional artifact: day N is always line
// N. The shuffle is deterministic (fixed seed), so regenerating from the
// same answers produces the same order — and -preserve pins the days
// already dealt: a regeneration deals only the NEW answer words into the
// slots beyond the last assigned day, never re-dealing a past or already
// scheduled word (WORDLE_SPEC §4.2).
package main

import (
	"bufio"
	"flag"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
)

// seed is part of the artifact's identity, like wordleEpoch: changing it
// re-deals every undealt future day, which is allowed only via a
// deliberate spec change, never casually.
const seed = 20261222

func main() {
	answersPath := flag.String("answers", "internal/games/wordle/data/answers.txt",
		"answers.txt (word<TAB>rank, WORDLE_SPEC §2.5)")
	outPath := flag.String("out", "internal/games/wordle/data/daily_order.txt",
		"daily_order.txt (one word per line, positional)")
	preserve := flag.Int("preserve", 0,
		"keep the first N lines of the existing order — days already dealt; pass the current day count when extending")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("gendaily: ")

	if err := run(*answersPath, *outPath, *preserve); err != nil {
		log.Fatal(err)
	}
}

func run(answersPath, outPath string, preserve int) error {
	answers, err := readAnswers(answersPath)
	if err != nil {
		return err
	}
	if len(answers) == 0 {
		return fmt.Errorf("answers.txt is empty — run genwords first")
	}
	answerSet := make(map[string]bool, len(answers))
	for _, a := range answers {
		answerSet[a] = true
	}

	fixed := make([]string, 0, preserve)
	if preserve > 0 {
		existing, err := readOrder(outPath)
		if err != nil {
			return err
		}
		if preserve > len(existing) {
			return fmt.Errorf("-preserve %d but existing order has only %d lines", preserve, len(existing))
		}
		fixed = existing[:preserve]
		for i, w := range fixed {
			if !answerSet[w] {
				return fmt.Errorf("existing order line %d (%q) is not in answers.txt — the order file and answers are inconsistent", i+1, w)
			}
		}
	}

	fixedSet := make(map[string]bool, len(fixed))
	for _, w := range fixed {
		fixedSet[w] = true
	}
	remaining := make([]string, 0, len(answers))
	for _, a := range answers {
		if !fixedSet[a] {
			remaining = append(remaining, a)
		}
	}

	fisherYates(remaining)

	order := make([]string, 0, len(fixed)+len(remaining))
	order = append(order, fixed...)
	order = append(order, remaining...)

	if err := writeLines(outPath, order); err != nil {
		return err
	}
	fmt.Printf("daily_order.txt: %d lines (%d preserved, %d dealt fresh, seed %d)\n",
		len(order), len(fixed), len(remaining), seed)
	return nil
}

// fisherYates shuffles deterministically under the fixed seed. Hand-rolled
// rather than rand.Shuffle so the deal is explicit and version-stable.
func fisherYates(xs []string) {
	state := uint64(seed)
	next := func(n int) int {
		// xorshift64* — small, deterministic, no dependencies.
		state ^= state >> 12
		state ^= state << 25
		state ^= state >> 27
		return int((state * 0x2545F4914F6CDD1D) % uint64(n))
	}
	for i := len(xs) - 1; i > 0; i-- {
		j := next(i + 1)
		xs[i], xs[j] = xs[j], xs[i]
	}
}

func readAnswers(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		word, _, ok := strings.Cut(line, "\t")
		if !ok {
			return nil, fmt.Errorf("%s: missing rank column: %q", path, line)
		}
		out = append(out, word)
	}
	return out, sc.Err()
}

func readOrder(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			out = append(out, line)
		}
	}
	return out, sc.Err()
}

func writeLines(path string, lines []string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, l := range slices.Clone(lines) {
		if _, err := fmt.Fprintln(f, l); err != nil {
			return err
		}
	}
	return nil
}

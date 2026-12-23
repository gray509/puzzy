// genwords builds the wordle word artifacts from upstream sources
// (WORDLE_SPEC §2). It reads only local files: the OEWN WNDB download is
// a documented manual step (data/SOURCES.md), which keeps this tool
// offline-capable and deterministic.
//
// Outputs (committed under -out, WORDLE_SPEC §2.5):
//
//	allowed.txt   lemmas + generated inflections + irregulars   (regenerated wholesale)
//	answers.txt   admitted lemmas: word<TAB>rank              (append-only by position)
//	freq.txt      verbatim copy of the -freq input            (build input, pinned)
//
// The one job of the frequency data is the answer admission cut
// (WORDLE_SPEC §2.4, §3): a lemma becomes an answer iff its rank is at or
// below -max-rank. Membership is permanent once admitted; a regeneration
// can append and correct ranks, never remove or reorder.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
)

func main() {
	src := flag.String("src", "upstream/oewn2025",
		"directory containing OEWN WNDB files (index.noun, verb.exc, ...)")
	freqPath := flag.String("freq", "freq.txt",
		"frequency list: word<TAB>rank per line, rank 1 = most common (WORDLE_SPEC §2.2)")
	out := flag.String("out", "internal/games/wordle/data",
		"output directory; artifacts are committed to the repo")
	maxRank := flag.Int("max-rank", 20000,
		"admit answers with frequency rank <= this (WORDLE_SPEC §2.4)")
	flag.Parse()
	log.SetFlags(0)
	log.SetPrefix("genwords: ")

	if err := run(*src, *freqPath, *out, *maxRank); err != nil {
		log.Fatal(err)
	}
}

func run(src, freqPath, out string, maxRank int) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}

	// --- dictionary side -------------------------------------------------
	// posSets holds every pure-alpha lemma of each POS, all lengths: the
	// short ones are inflection bases. The five-letter view (WORDLE_SPEC
	// §2.4's "5-letter lemma union") is derived next and is the only set
	// that feeds allowed.txt / answers.txt.
	posSets, err := parseIndexDir(src)
	if err != nil {
		return err
	}
	allLemmas := unionSets(posSets)
	lemmas := fiveLetter(allLemmas)

	irregular, err := parseExcDir(src)
	if err != nil {
		return err
	}

	generated := generateInflections(posSets)
	extra, err := readWordLines(filepath.Join(out, "allowlist-extra.txt"))
	if err != nil {
		return err
	}

	allowed := make([]string, 0, len(lemmas)+len(irregular)+len(generated)+len(extra))
	allowed = append(allowed, setToSlice(lemmas)...)
	allowed = append(allowed, setToSlice(irregular)...)
	allowed = append(allowed, setToSlice(generated)...)
	allowed = append(allowed, extra...)
	slices.Sort(allowed)
	allowed = slices.Compact(allowed)

	// --- answers side (admission cut, WORDLE_SPEC §3) ---------------------
	freq, freqSkipped, err := loadFreq(freqPath)
	if err != nil {
		return err
	}
	answersPath := filepath.Join(out, "answers.txt")
	existing, err := readAnswers(answersPath)
	if err != nil {
		return err
	}
	answers := admitAnswers(lemmas, freq, maxRank, existing)

	// answers ⊆ allowed is a construction guarantee (answers are lemmas);
	// assert it anyway so a future edit to either stage can't silently
	// break the game's most basic rule.
	allowedSet := sliceToSet(allowed)
	for _, a := range answers {
		if !allowedSet[a.word] {
			return fmt.Errorf("answer %q is not in allowed — construction invariant broken", a.word)
		}
	}

	if err := writeLines(filepath.Join(out, "allowed.txt"), allowed); err != nil {
		return err
	}
	if err := writeAnswers(answersPath, answers); err != nil {
		return err
	}
	if err := copyFile(freqPath, filepath.Join(out, "freq.txt")); err != nil {
		return err
	}

	// --- report (the eyeball-pass input, WORDLE_SPEC §2.6) ----------------
	appended := len(answers) - len(existing)
	byRank := slices.Clone(answers)
	sort.Slice(byRank, func(i, j int) bool { return byRank[i].rank < byRank[j].rank })

	fmt.Printf("lemmas (5-letter): %d (n %d / v %d / a %d / r %d)\n",
		len(lemmas), countFive(posSets["n"]), countFive(posSets["v"]), countFive(posSets["a"]), countFive(posSets["r"]))
	fmt.Printf("inflection bases:  %d lemmas scanned (all lengths)\n", len(allLemmas))
	fmt.Printf("irregulars (.exc): %d\n", len(irregular))
	fmt.Printf("generated (5-let): %d\n", len(generated))
	fmt.Printf("extras:            %d\n", len(extra))
	fmt.Printf("allowed.txt:       %d\n", len(allowed))
	fmt.Printf("answers.txt:       %d (%d appended, %d existing)\n",
		len(answers), appended, len(existing))
	fmt.Printf("freq.txt:          %d usable entries (%d skipped: contractions, possessives, non-alpha)\n",
		len(freq), freqSkipped)

	tail := min(20, len(byRank))
	fmt.Println("tail (least-common admitted — the eyeball zone):")
	for _, a := range byRank[len(byRank)-tail:] {
		fmt.Printf("  %-6s rank %d\n", a.word, a.rank)
	}
	return nil
}

// admitAnswers applies the frequency cut with the append-only contract:
// existing lines keep their position (practice IDs sign positions into
// this file, WORDLE_SPEC §2.5); their ranks may be corrected in place;
// new qualifying lemmas are appended ordered by rank.
func admitAnswers(lemmas map[string]bool, freq map[string]int, maxRank int, existing []answerEntry) []answerEntry {
	out := slices.Clone(existing)
	have := make(map[string]bool, len(existing))
	for i, e := range out {
		have[e.word] = true
		if r, ok := freq[e.word]; ok && r != e.rank {
			out[i].rank = r
		}
	}
	var fresh []answerEntry
	for w := range lemmas {
		if have[w] {
			continue
		}
		r, ok := freq[w]
		if !ok || r > maxRank {
			continue
		}
		fresh = append(fresh, answerEntry{word: w, rank: r})
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].rank < fresh[j].rank })
	return append(out, fresh...)
}

func unionSets(sets map[string]map[string]bool) map[string]bool {
	all := make(map[string]bool)
	for _, s := range sets {
		for w := range s {
			all[w] = true
		}
	}
	return all
}

// fiveLetter extracts the exactly-five-letter view of a lemma set
// (WORDLE_SPEC §2.4): the only words that can be answers, and the only
// lemmas allowed.txt takes directly from the index files.
func fiveLetter(set map[string]bool) map[string]bool {
	out := make(map[string]bool)
	for w := range set {
		if len(w) == 5 {
			out[w] = true
		}
	}
	return out
}

func countFive(set map[string]bool) int {
	n := 0
	for w := range set {
		if len(w) == 5 {
			n++
		}
	}
	return n
}

func setToSlice(s map[string]bool) []string {
	out := make([]string, 0, len(s))
	for w := range s {
		out = append(out, w)
	}
	return out
}

func sliceToSet(xs []string) map[string]bool {
	s := make(map[string]bool, len(xs))
	for _, x := range xs {
		s[x] = true
	}
	return s
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// wordRE validates word characters: exactly [a-z]. Multi-word lemmas
// ("freeze_off"), hyphens, apostrophes, and capitals all fail it. The
// exactly-five-letter requirement is a separate, explicit length check
// applied wherever WORDLE_SPEC §2.3–2.4 demands it (lemma view, .exc
// forms, generated outputs, allowlist extras).
var wordRE = regexp.MustCompile(`^[a-z]+$`)

var indexFiles = []struct {
	name string // file in the WNDB distribution
	pos  string // one-letter POS code used in the index records
}{
	{"index.noun", "n"},
	{"index.verb", "v"},
	{"index.adj", "a"},
	{"index.adv", "r"},
}

var excFiles = []string{"noun.exc", "verb.exc", "adj.exc", "adv.exc"}

// parseIndexDir reads the four WNDB index files into per-POS lemma sets.
//
// Record shape ( wndb(5WN) ): lemma, one-letter POS code, synset count,
// pointer count, pointer symbols, sense count, tag count, then one
// synset offset per sense. Records with few pointers have as few as
// seven fields, so the shape check must be minimal: field 1 is the POS
// letter and field 2 parses as a non-negative integer. The license
// header's prose never satisfies either.
func parseIndexDir(dir string) (map[string]map[string]bool, error) {
	sets := make(map[string]map[string]bool, len(indexFiles))
	for _, f := range indexFiles {
		set, err := parseIndexFile(filepath.Join(dir, f.name), f.pos)
		if err != nil {
			return nil, err
		}
		sets[f.pos] = set
	}
	return sets, nil
}

func parseIndexFile(path, pos string) (map[string]bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	set := make(map[string]bool)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 7 || fields[1] != pos || !wordRE.MatchString(fields[0]) {
			continue
		}
		if n, err := strconv.Atoi(fields[2]); err != nil || n < 1 {
			continue // header prose, or a record with no synsets
		}
		set[fields[0]] = true
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return set, nil
}

// parseExcDir reads the WNDB exception lists ("form base" pairs, e.g.
// "dying die") and keeps exactly-five-letter forms (WORDLE_SPEC §2.3).
func parseExcDir(dir string) (map[string]bool, error) {
	out := make(map[string]bool)
	for _, name := range excFiles {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue // e.g. adv.exc is absent in some releases
			}
			return nil, err
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) != 2 || !wordRE.MatchString(fields[0]) {
				continue
			}
			if len(fields[0]) == 5 {
				out[fields[0]] = true
			}
		}
		f.Close()
		if err := sc.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return out, nil
}

// answerEntry is one line of answers.txt: word<TAB>rank.
type answerEntry struct {
	word string
	rank int
}

// loadFreq reads word<TAB>rank lines into a map. Entries whose word part
// isn't pure [a-z] (contractions like "it's", possessives, stray tokens)
// are skipped and counted: they could never intersect the OEWN lemma set
// anyway, but the count is reported so a corpus surprise stays visible.
func loadFreq(path string) (map[string]int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()

	freq := make(map[string]int)
	skipped := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		word, rank, ok := strings.Cut(line, "\t")
		if !ok || !wordRE.MatchString(word) {
			skipped++
			continue
		}
		r, err := strconv.Atoi(rank)
		if err != nil {
			return nil, 0, fmt.Errorf("freq.txt: bad rank in %q", line)
		}
		freq[word] = r
	}
	return freq, skipped, sc.Err()
}

// readAnswers loads the existing answers.txt, if any. A missing file is
// the first-generation case, not an error.
func readAnswers(path string) ([]answerEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var out []answerEntry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		word, rank, ok := strings.Cut(line, "\t")
		if !ok || !wordRE.MatchString(word) {
			return nil, fmt.Errorf("answers.txt: bad line %q", line)
		}
		r, err := strconv.Atoi(rank)
		if err != nil {
			return nil, fmt.Errorf("answers.txt: bad rank in %q", line)
		}
		out = append(out, answerEntry{word: word, rank: r})
	}
	return out, sc.Err()
}

func writeAnswers(path string, entries []answerEntry) error {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "%s\t%d\n", e.word, e.rank)
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// readWordLines reads a one-word-per-line file; a missing file is an
// empty list (used for the optional allowlist-extra.txt). Words must be
// exactly five letters — build-time strictness is free.
func readWordLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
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
		if len(line) != 5 || !wordRE.MatchString(line) {
			return nil, fmt.Errorf("%s: %q is not a five-letter [a-z] word", path, line)
		}
		out = append(out, line)
	}
	return out, sc.Err()
}

func writeLines(path string, lines []string) error {
	var b strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&b, "%s\n", l)
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

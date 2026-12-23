package main

import "strings"

// Regular-inflection generation (WORDLE_SPEC §2.4). WordNet index files
// store lemmas only ("crane", not "cranes"); inflections are produced by
// these rules plus the .exc exception lists. Only exactly-five-letter
// outputs are kept (the caller filters), which is why short bases matter:
// "roped" comes from "rope" (4), "acted" from "act" (3), "boxes" from
// "box" (3), "going" from "go" (2).
//
// The doubling rule is load-bearing, not pedantry: without it, "hop"
// would generate "hoped" (a real word with the wrong meaning) and "big"
// would generate "biger" (not a word at all). Doubling pushes those
// candidates past five letters, where the length filter drops them.

func isVowel(b byte) bool {
	switch b {
	case 'a', 'e', 'i', 'o', 'u':
		return true
	}
	return false
}

// endsInSibilant: bases whose -s/-ed suffix becomes -es.
func endsInSibilant(w string) bool {
	return strings.HasSuffix(w, "s") || strings.HasSuffix(w, "x") ||
		strings.HasSuffix(w, "z") || strings.HasSuffix(w, "ch") ||
		strings.HasSuffix(w, "sh")
}

// cvc reports whether w ends in the consonant-vowel-consonant doubling
// environment. w, x, y never double.
func cvc(w string) bool {
	if len(w) < 3 {
		return false
	}
	c1, v, c2 := w[len(w)-3], w[len(w)-2], w[len(w)-1]
	return !isVowel(c1) && isVowel(v) && !isVowel(c2) &&
		c2 != 'w' && c2 != 'x' && c2 != 'y'
}

func endsInConsonantY(w string) bool {
	return strings.HasSuffix(w, "y") && len(w) > 1 && !isVowel(w[len(w)-2])
}

// pluralForms returns plural candidates for a noun (also the 3sg
// candidates for a verb — English reuses the same rules).
func pluralForms(w string) []string {
	switch {
	case endsInSibilant(w):
		return []string{w + "es"}
	case endsInConsonantY(w):
		return []string{w[:len(w)-1] + "ies"}
	default:
		return []string{w + "s"}
	}
}

// verbForms returns 3sg, past, and -ing candidates.
func verbForms(w string) []string {
	var out []string
	out = append(out, pluralForms(w)...)

	// past
	switch {
	case strings.HasSuffix(w, "e"):
		out = append(out, w+"d") // rope -> roped
	case endsInConsonantY(w):
		out = append(out, w[:len(w)-1]+"ied") // try -> tried
	case cvc(w):
		out = append(out, w+string(w[len(w)-1])+"ed") // hop -> hopped
	default:
		out = append(out, w+"ed") // act -> acted
	}

	// -ing
	switch {
	case strings.HasSuffix(w, "ie"):
		out = append(out, w[:len(w)-2]+"ying") // die -> dying
	case strings.HasSuffix(w, "e"):
		out = append(out, w[:len(w)-1]+"ing") // hope -> hoping
	case cvc(w):
		out = append(out, w+string(w[len(w)-1])+"ing") // hop -> hopping
	default:
		out = append(out, w+"ing") // go -> going
	}
	return out
}

// adjForms returns comparative and superlative candidates.
func adjForms(w string) []string {
	var cmp, sup string
	switch {
	case strings.HasSuffix(w, "e"):
		cmp, sup = w+"r", w+"st" // rare -> rarer / rarest
	case endsInConsonantY(w):
		stem := w[:len(w)-1]
		cmp, sup = stem+"ier", stem+"iest" // dry -> drier / driest
	case cvc(w):
		dbl := w + string(w[len(w)-1])
		cmp, sup = dbl+"er", dbl+"est" // big -> bigger / biggest
	default:
		cmp, sup = w+"er", w+"est" // low -> lower / lowest
	}
	return []string{cmp, sup}
}

// generateInflections runs every lemma of each POS through the rules for
// that POS and keeps exactly-five-letter outputs.
func generateInflections(posSets map[string]map[string]bool) map[string]bool {
	out := make(map[string]bool)
	for pos, set := range posSets {
		for w := range set {
			var candidates []string
			switch pos {
			case "n":
				candidates = pluralForms(w)
			case "v":
				candidates = verbForms(w)
			case "a":
				candidates = adjForms(w)
			case "r":
				continue // adverbs don't inflect
			}
			for _, c := range candidates {
				if len(c) == 5 && wordRE.MatchString(c) {
					out[c] = true
				}
			}
		}
	}
	return out
}

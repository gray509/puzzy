package main

import "testing"

// WORDLE_SPEC §12: morphology rules get the same table-driven treatment
// as the pattern algorithm.
func TestPluralForms(t *testing.T) {
	tests := []struct {
		in   string
		want string
		note string
	}{
		{"crane", "cranes", "plain +s"},
		{"box", "boxes", "sibilant +es"},
		{"ash", "ashes", "sibilant sh +es"},
		{"city", "cities", "consonant+y -> ies"},
		{"duty", "duties", "consonant+y -> ies"},
		{"prey", "preys", "vowel+y keeps +s"},
	}
	for _, tt := range tests {
		got := pluralForms(tt.in)
		if len(got) != 1 || got[0] != tt.want {
			t.Errorf("pluralForms(%q) = %v, want [%s] (%s)", tt.in, got, tt.want, tt.note)
		}
	}
}

func TestVerbForms(t *testing.T) {
	tests := []struct {
		in   string
		want []string
		note string
	}{
		{"rope", []string{"ropes", "roped", "roping"}, "e-final: +s, +d, e-drop +ing"},
		{"act", []string{"acts", "acted", "acting"}, "plain +s/+ed/+ing"},
		{"box", []string{"boxes", "boxed", "boxing"}, "sibilant 3sg only"},
		{"try", []string{"tries", "tried", "trying"}, "consonant+y"},
		{"hop", []string{"hops", "hopped", "hopping"}, "CVC doubling — no fake 'hoped'"},
		{"die", []string{"dies", "died", "dying"}, "ie -> y+ing"},
		{"go", []string{"gos", "goed", "going"}, "irregular forms come from .exc: 'goes'/'went' are exception-list entries, the rule outputs are length-filtered away"},
	}
	for _, tt := range tests {
		got := verbForms(tt.in)
		if len(got) != len(tt.want) {
			t.Fatalf("verbForms(%q) = %v, want %v", tt.in, got, tt.want)
		}
		for i := range tt.want {
			if got[i] != tt.want[i] {
				t.Errorf("verbForms(%q)[%d] = %q, want %q (%s)", tt.in, i, got[i], tt.want[i], tt.note)
			}
		}
	}
}

func TestAdjForms(t *testing.T) {
	tests := []struct {
		in   string
		want []string
		note string
	}{
		{"rare", []string{"rarer", "rarest"}, "e-final"},
		{"dry", []string{"drier", "driest"}, "consonant+y -> ier/iest"},
		{"big", []string{"bigger", "biggest"}, "CVC doubling — no fake 'biger'"},
		{"low", []string{"lower", "lowest"}, "w never doubles"},
	}
	for _, tt := range tests {
		got := adjForms(tt.in)
		if len(got) != len(tt.want) || got[0] != tt.want[0] || got[1] != tt.want[1] {
			t.Errorf("adjForms(%q) = %v, want %v (%s)", tt.in, got, tt.want, tt.note)
		}
	}
}

// generateInflections must keep only five-letter outputs: the doubling
// cases above (hopped, bigger) are exactly the ones the length filter
// exists to drop, and plain five-letter lemmas produce six-letter forms
// that never reach allowed.txt.
func TestGenerateInflectionsKeepsOnlyFive(t *testing.T) {
	posSets := map[string]map[string]bool{
		"n": {"crane": true, "city": true, "box": true},
		"v": {"rope": true, "act": true, "hop": true, "go": true, "die": true},
		"a": {"dry": true, "big": true, "low": true},
	}
	got := generateInflections(posSets)

	want := map[string]bool{
		// present (exactly five letters)
		"boxes": true, // 3-letter base + es
		"roped": true, // 4-letter e-final base + d
		"ropes": true, // 4-letter base + s
		"acted": true, // 3-letter base + ed
		"going": true, // 2-letter base + ing
		"dying": true, // ie -> y + ing
		"drier": true, // 3-letter base, consonant+y -> ier
		"lower": true, // 3-letter base + er (w never doubles)

		// absent (length filter)
		"cranes": false, // crane+s = 6
		"cities": false, // city+ies = 6
		"acts":   false, // act+s = 4
		"hoping": false, // hop takes doubling -> hopping (7); 'hoping' is wrong anyway
		"biger":  false, // the doubling rule prevents this form entirely
	}
	for w, shouldExist := range want {
		if got[w] == shouldExist {
			continue
		}
		if shouldExist {
			t.Errorf("generateInflections: %q missing", w)
		} else {
			t.Errorf("generateInflections: %q present (should have been length-filtered or prevented by doubling)", w)
		}
	}
}

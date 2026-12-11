package draft

import "github.com/KLIXPERT-io/interlink/textnorm"

// Jaccard5 is the Jaccard similarity of the character 5-grams of a and b,
// from 0 (nothing in common) to 1 (the same). Both texts are compared in
// their textnorm.Key form, so case, umlaut spelling and punctuation do not
// count. A text shorter than five characters is one gram. Jaccard5 is 0 when
// either text has no words.
//
// Character grams catch the "series of nearly identical standard sentences"
// the plan forbids (ILA): two insertions that differ in one place name or
// one inflection still share most of their grams.
func Jaccard5(a, b string) float64 {
	ga, gb := grams5(a), grams5(b)
	if len(ga) == 0 || len(gb) == 0 {
		return 0
	}
	common := 0
	for g := range ga {
		if _, ok := gb[g]; ok {
			common++
		}
	}
	return float64(common) / float64(len(ga)+len(gb)-common)
}

func grams5(s string) map[string]struct{} {
	r := []rune(textnorm.Key(s))
	if len(r) == 0 {
		return nil
	}
	if len(r) < 5 {
		return map[string]struct{}{string(r): {}}
	}
	out := make(map[string]struct{}, len(r)-4)
	for i := 0; i+5 <= len(r); i++ {
		out[string(r[i:i+5])] = struct{}{}
	}
	return out
}

package draft

import "math"

// Pick returns the index of the best candidate that passed every check: the
// highest score, scores[i] belonging to results[i]. A missing or NaN score
// (the judge declined to answer) ranks below every real score. Ties go to
// the shorter insertion, then to the earlier candidate. ok is false when no
// candidate passed.
func Pick(results []Result, scores []float64) (best int, ok bool) {
	score := func(i int) float64 {
		if i < len(scores) && !math.IsNaN(scores[i]) {
			return scores[i]
		}
		return math.Inf(-1)
	}
	best = -1
	for i, r := range results {
		if !r.OK() {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		if si, sb := score(i), score(best); si != sb {
			if si > sb {
				best = i
			}
			continue
		}
		if b := results[best]; r.Words < b.Words || r.Words == b.Words && len(r.Insert.Text) < len(b.Insert.Text) {
			best = i
		}
	}
	return best, best >= 0
}

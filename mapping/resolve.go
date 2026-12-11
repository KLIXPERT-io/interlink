package mapping

import (
	"net/url"
	"strings"

	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Match is one target found by Resolve.
type Match struct {
	Target Target `json:"target"`
	// By names what matched: url, path, main_keyword, keyword or link_variant.
	By string `json:"by"`
	// Phrase is the phrase of the target that matched, for keyword lookups.
	Phrase string `json:"phrase,omitempty"`
	// Strength is exact (same words), compact (same letters, different
	// spacing or hyphens) or similar (same words in another order or form).
	Strength string `json:"strength"`
}

// Resolve finds the targets a query names. A query that starts with "/" is a
// path; one with a scheme is a URL; anything else is a keyword. For a keyword
// only the strongest kind of match is returned: exact matches hide compact
// ones, which hide similar ones. More than one match means the query is
// ambiguous; the caller must ask, not pick (Internal Links Agents §4 A).
func Resolve(s *Snapshot, query string) []Match {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if strings.HasPrefix(q, "/") {
		var out []Match
		for _, t := range s.Targets {
			if u, err := url.Parse(t.URL); err == nil && u.Path == q {
				out = append(out, Match{Target: t, By: "path", Strength: "exact"})
			}
		}
		return out
	}
	if strings.Contains(q, "://") {
		canon, uerr := CanonicalURL(q)
		var out []Match
		for _, t := range s.Targets {
			if uerr == nil && t.URL == canon {
				out = append(out, Match{Target: t, By: "url", Strength: "exact"})
			}
		}
		return out
	}

	var exact, compact, similar []Match
	key, ckey := textnorm.Key(q), textnorm.CompactKey(q)
	for _, t := range s.Targets {
		an, err := textnorm.For(t.Language)
		if err != nil {
			continue
		}
		bkey := an.BagKey(q)
		var best *Match
		for _, p := range t.Anchors() {
			by := "keyword"
			switch {
			case p == t.MainKeyword:
				by = "main_keyword"
			case !containsKey(t.Keywords, p):
				by = "link_variant"
			}
			m := Match{Target: t, By: by, Phrase: p}
			switch {
			case textnorm.Key(p) == key:
				m.Strength = "exact"
			case textnorm.CompactKey(p) == ckey:
				m.Strength = "compact"
			case an.BagKey(p) == bkey:
				m.Strength = "similar"
			default:
				continue
			}
			if best == nil || strength(m.Strength) < strength(best.Strength) {
				best = &m
			}
		}
		if best == nil {
			continue
		}
		switch best.Strength {
		case "exact":
			exact = append(exact, *best)
		case "compact":
			compact = append(compact, *best)
		default:
			similar = append(similar, *best)
		}
	}
	switch {
	case len(exact) > 0:
		return exact
	case len(compact) > 0:
		return compact
	default:
		return similar
	}
}

func strength(s string) int {
	switch s {
	case "exact":
		return 0
	case "compact":
		return 1
	}
	return 2
}

func containsKey(list []string, p string) bool {
	k := textnorm.Key(p)
	for _, x := range list {
		if textnorm.Key(x) == k {
			return true
		}
	}
	return false
}

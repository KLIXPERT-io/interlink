// Package match finds the phrases of the keyword mapping in a text: the rules
// half of plan §6.1 step 2. It decides which words could become a link and to
// which target. Whether the link is allowed is guard's job, and whether the
// meaning fits is the judge's.
//
// A text is split into words (textnorm.Tokenize) and every run of words, a
// window, is compared with the phrases. Four rules say when a window counts as
// a phrase, from strongest to weakest:
//
//   - exact: the same words after folding (case, NFC, ä/ae, ö/oe, ü/ue, ß/ss).
//     "sardinien-urlaub" is an exact match of "Sardinien Urlaub", because a
//     hyphen separates words like a space does.
//   - compact: the same letters once the separators are gone, so a compound
//     meets its spelled-out form: "Sardinienurlaub" = "Sardinien Urlaub". This
//     works in both directions, a compound in the text and a compound in the
//     mapping.
//   - stem: the same German stems word by word ("Kreta-Urlaubs" = "Kreta
//     Urlaub", "griechischen Inseln" = "griechische Insel"), or a compound whose
//     last part is inflected ("Sardinienurlaubs" = "Sardinien Urlaub"). German
//     inflects a compound at its end, so only the last part is stemmed there.
//   - order: the same content words in another order, with nothing but the
//     analyzer's function words between them ("Urlaub auf Sardinien" =
//     "Sardinien Urlaub"). The mapping never wrote this form, so the hit is
//     marked Derived and needs a higher judge score.
//
// When several rules match one window, the strongest names the hit. The
// stem rule is only as good as the Snowball stemmer: it drops umlauts, so
// "Römer" gets the stem of "Rom". Telling those apart is the judge's job.
//
// Matching is by whole words: a window starts and ends at word boundaries, so
// "Rom" never matches inside "Romantik". A window never crosses punctuation
// or a line break; only spaces and hyphens may sit between its words. So a
// phrase is never found across a sentence end, a comma or a list break.
//
// When windows overlap, the longest wins (counted in words). Two overlapping
// windows of the same length that point to different targets are a tie: the
// matcher cannot tell which one the author meant, so it reports one Hit with
// several Targets and the guard skips it as ambiguous. A window that matches
// phrases of several targets is ambiguous in the same way, whichever rule
// matched each of them: this is how a keyword_overlap in the mapping stays
// unlinked until the team resolves it.
//
// The index is a set of hash maps over the keys of every phrase. Find looks up
// each window that could still grow into a phrase, and stops a window as soon
// as no phrase starts with it, so a paragraph costs a few map lookups per
// word whatever the size of the mapping.
//
// Everything here is pure: no I/O, no clock, no environment. An Index is safe
// for concurrent use once New returns.
package match

import (
	"cmp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Where a phrase comes from. The order is the order of preference when one
// window matches several phrases of the same target.
const (
	SourceMainKeyword = "main_keyword"
	SourceKeyword     = "keyword"
	SourceLinkVariant = "link_variant"
	// SourceParaphrase is a phrase suggested by the drafter (Optimize D). It
	// counts only where it occurs in the text, which the matcher confirms.
	SourceParaphrase = "paraphrase"
)

// The rules a window can match by, strongest first (ledger.Match.Via).
const (
	ViaExact   = "exact"
	ViaCompact = "compact"
	ViaStem    = "stem"
	ViaOrder   = "order"
)

const (
	viaExact = iota
	viaCompact
	viaStem
	viaOrder
)

var viaNames = [...]string{ViaExact, ViaCompact, ViaStem, ViaOrder}

// DefaultMaxGap is the most function words the order rule allows in a row
// between two content words: "Urlaub in der Toskana" has two.
const DefaultMaxGap = 2

// Phrase is one phrase the index looks for.
type Phrase struct {
	// Text is the phrase as the mapping writes it.
	Text string `json:"text"`
	// Target is the canonical URL of the target the phrase links to. The
	// guard's protection index uses it as a free label instead.
	Target string `json:"target"`
	// Source is main_keyword, keyword, link_variant or paraphrase.
	Source string `json:"source,omitempty"`
	// Derived marks a phrase that is not in the mapping (a paraphrase); every
	// hit of it is derived.
	Derived bool `json:"derived,omitempty"`
}

// Phrases lists every anchor phrase of every target in the snapshot: main
// keyword, keywords and link variants, in snapshot order. Paused targets are
// included, because their phrases still take part in ambiguity and the guard
// reports the pause instead of the matcher hiding it.
//
// An index works in one language, so a snapshot with targets in several
// languages needs one index per language, each built from the phrases of its
// own targets.
func Phrases(s *mapping.Snapshot) []Phrase {
	var out []Phrase
	for _, t := range s.Targets {
		add := func(text, source string) {
			if strings.TrimSpace(text) != "" {
				out = append(out, Phrase{Text: text, Target: t.URL, Source: source})
			}
		}
		add(t.MainKeyword, SourceMainKeyword)
		for _, k := range t.Keywords {
			add(k, SourceKeyword)
		}
		for _, v := range t.LinkVariants {
			add(v, SourceLinkVariant)
		}
	}
	return out
}

// Options tune an index. The zero value is the default.
type Options struct {
	// MaxTokens caps a window at this many words. Zero means no cap beyond
	// what the phrases themselves need.
	MaxTokens int
	// MaxGap is the most function words in a row the order rule allows
	// between two content words. Zero means DefaultMaxGap; a negative value
	// allows none, so the order rule only swaps adjacent words.
	MaxGap int
}

// Hit is one place in a text where a phrase was found.
type Hit struct {
	// Span is the hit's byte range in the text; Anchor is text[Start:End].
	Span   content.Span `json:"span"`
	Anchor string       `json:"anchor"`
	// Targets are the target URLs the hit points to, sorted. More than one
	// means the hit is ambiguous and must not be linked.
	Targets []string `json:"targets"`
	// Phrase is the phrase that matched, as the mapping writes it. For an
	// ambiguous hit it is the strongest of the phrases involved.
	Phrase string `json:"phrase"`
	// Via is the strongest rule that matched: exact, compact, stem or order.
	Via string `json:"via"`
	// Source is where Phrase comes from: main_keyword, keyword, link_variant
	// or paraphrase.
	Source string `json:"source,omitempty"`
	// Derived is true for a word-order match or a paraphrase: a form the
	// mapping did not write, which needs a higher judge score.
	Derived bool `json:"derived,omitempty"`
}

// Ambiguous reports whether the hit points to more than one target.
func (h Hit) Ambiguous() bool { return len(h.Targets) > 1 }

// Index finds a fixed set of phrases in texts.
type Index struct {
	a       *textnorm.Analyzer
	opt     Options
	entries []entry

	exact, compact, stem, cstem, bag map[string][]int32
	// What a window may still grow into. A window stops as soon as no phrase
	// starts with it: exactPre and stemPre hold every word-boundary prefix
	// of the exact and stem keys; compactKeys are the compact keys, sorted,
	// because a compound can split anywhere and a word-boundary set would
	// not do.
	exactPre, stemPre map[string]bool
	compactKeys       []string
	// bagStems are the stems of every content word of an order phrase; an
	// order window stops at a content word outside this set.
	bagStems map[string]bool
	maxBag   int
}

type entry struct {
	Phrase
	rank int // preference by Source
}

// New builds an index over the phrases. Phrases without a word are ignored.
func New(a *textnorm.Analyzer, phrases []Phrase, opt Options) *Index {
	if opt.MaxGap == 0 {
		opt.MaxGap = DefaultMaxGap
	}
	ix := &Index{
		a: a, opt: opt,
		exact: map[string][]int32{}, compact: map[string][]int32{}, stem: map[string][]int32{},
		cstem: map[string][]int32{}, bag: map[string][]int32{}, bagStems: map[string]bool{},
		exactPre: map[string]bool{}, stemPre: map[string]bool{},
	}
	for _, p := range phrases {
		k, ok := keysOf(a, p.Text)
		if !ok {
			continue
		}
		id := int32(len(ix.entries))
		ix.entries = append(ix.entries, entry{Phrase: p, rank: sourceRank(p.Source)})
		ix.exact[k.exact] = append(ix.exact[k.exact], id)
		ix.compact[k.compact] = append(ix.compact[k.compact], id)
		ix.stem[k.stem] = append(ix.stem[k.stem], id)
		addPrefixes(ix.exactPre, k.exact)
		addPrefixes(ix.stemPre, k.stem)
		ix.cstem[k.cstem] = append(ix.cstem[k.cstem], id)
		if len(k.content) >= 2 {
			ix.bag[k.bag] = append(ix.bag[k.bag], id)
			for _, s := range k.content {
				ix.bagStems[s] = true
			}
			ix.maxBag = max(ix.maxBag, len(k.content))
		}
	}
	ix.compactKeys = slices.Concat(sortedKeys(ix.compact), sortedKeys(ix.cstem))
	slices.Sort(ix.compactKeys)
	return ix
}

// Len is the number of phrases in the index.
func (ix *Index) Len() int { return len(ix.entries) }

func sourceRank(s string) int {
	switch s {
	case SourceMainKeyword:
		return 0
	case SourceKeyword:
		return 1
	case SourceLinkVariant:
		return 2
	case SourceParaphrase:
		return 3
	}
	return 4
}

// keys are the forms of one phrase that the rules compare.
type keys struct {
	exact   string   // folded words, space separated
	compact string   // folded words, no separator
	stem    string   // stems, space separated
	cstem   string   // folded words, no separator, the last one stemmed; flattened
	bag     string   // sorted stems of the content words
	content []string // stems of the content words
}

func keysOf(a *textnorm.Analyzer, s string) (keys, bool) {
	toks := textnorm.Tokenize(s)
	n := len(toks)
	if n == 0 {
		return keys{}, false
	}
	norms := make([]string, n)
	stems := make([]string, n)
	var k keys
	for i, t := range toks {
		norms[i] = t.Norm
		stems[i] = stem(a, s[t.Start:t.End])
		if !a.IsStopword(t.Norm) {
			k.content = append(k.content, stems[i])
		}
	}
	k.exact = strings.Join(norms, " ")
	k.compact = strings.Join(norms, "")
	k.stem = strings.Join(stems, " ")
	k.cstem = flatten(a, strings.Join(norms[:n-1], "")+stems[n-1])
	bag := slices.Clone(k.content)
	if len(bag) == 0 { // only function words: compare them all, as textnorm.BagKey does
		bag = slices.Clone(stems)
	}
	slices.Sort(bag)
	k.bag = strings.Join(bag, " ")
	return k, true
}

// stem is the analyzer's stem of one word, flattened.
func stem(a *textnorm.Analyzer, word string) string { return flatten(a, a.Stem(word)) }

// flatten writes ae, oe and ue as a, o and u in a German stem key. The
// Snowball German stemmer turns ä into a but leaves a written-out ae alone,
// so without this "Straende" and "Strände", or "Staedte-Reisen" and
// "Städtereise", would have different stems although their folded words are
// equal. It drops every e that follows a kept a, o or u, which makes it
// idempotent and lets a compound's stem and its parts' stems meet. Only
// stem keys are flattened, on both sides alike; exact and compact keys keep
// the folded words.
func flatten(a *textnorm.Analyzer, s string) string {
	if a.Lang() != "de" || !strings.Contains(s, "e") {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == 'e' && len(b) > 0 {
			if last := b[len(b)-1]; last == 'a' || last == 'o' || last == 'u' {
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

// Same reports whether two phrases count as the same under the matcher's
// rules: one would match the other as a whole by any rule, the order rule
// included. The guard uses it for never_anchor: a forbidden phrase stays
// forbidden in every spelling the matcher would accept.
func (ix *Index) Same(a, b string) bool { return Same(ix.a, a, b) }

// Same is Index.Same for callers that have an analyzer but no index.
func Same(an *textnorm.Analyzer, a, b string) bool {
	ka, oka := keysOf(an, a)
	kb, okb := keysOf(an, b)
	if !oka || !okb {
		return false
	}
	return ka.exact == kb.exact || ka.compact == kb.compact || ka.stem == kb.stem ||
		ka.cstem == kb.cstem || ka.bag == kb.bag
}

// tok is one word of the text with the forms the rules compare.
type tok struct {
	norm, stem string
	stop       bool
	start, end int
}

// raw is one phrase matching one window by one rule.
type raw struct {
	i, j int // first and last word of the window
	e    int32
	via  int
}

// window is every phrase matching one run of words, i..j.
type window struct {
	i, j    int
	best    raw
	targets []string
}

func (w window) words() int { return w.j - w.i + 1 }

func (w window) overlaps(o window) bool { return w.i <= o.j && o.i <= w.j }

// Find returns the hits in text after the longest-match rule, sorted by
// position. Overlapping hits never come back: of two overlapping windows the
// longer one wins, and a tie between different targets becomes one ambiguous
// hit that covers both.
func (ix *Index) Find(text string) []Hit {
	toks, ws := ix.windows(text)
	if len(ws) == 0 {
		return nil
	}
	slices.SortFunc(ws, func(a, b window) int {
		return cmp.Or(cmp.Compare(b.words(), a.words()), cmp.Compare(a.i, b.i), cmp.Compare(a.j, b.j))
	})
	var taken, blocked []window
	for k := 0; k < len(ws); {
		n := ws[k].words()
		end := k
		for end < len(ws) && ws[end].words() == n {
			end++
		}
		var free []window
		for _, w := range ws[k:end] {
			if !slices.ContainsFunc(blocked, w.overlaps) {
				free = append(free, w)
			}
		}
		// free is sorted by start: overlapping ties form contiguous runs.
		for a := 0; a < len(free); {
			b, hi := a+1, free[a].j
			for b < len(free) && free[b].i <= hi {
				hi = max(hi, free[b].j)
				b++
			}
			w, region := ix.settle(free[a:b])
			taken = append(taken, w)
			blocked = append(blocked, region)
			a = b
		}
		k = end
	}
	slices.SortFunc(taken, func(a, b window) int { return cmp.Compare(a.i, b.i) })
	out := make([]Hit, len(taken))
	for i, w := range taken {
		out[i] = ix.hit(text, toks, w)
	}
	return out
}

// settle decides a run of overlapping windows of equal length. If they all
// point to one target, the strongest (then the earliest) is the hit. If they
// point to several, nobody can tell which phrase the author meant: the hit
// covers all of them and lists every target. Either way the whole run's
// region is blocked for shorter windows.
func (ix *Index) settle(run []window) (hit, region window) {
	best := run[0]
	var targets []string
	region = run[0]
	for _, w := range run {
		if ix.better(w.best, best.best) {
			best = w
		}
		region.i, region.j = min(region.i, w.i), max(region.j, w.j)
		targets = append(targets, w.targets...)
	}
	slices.Sort(targets)
	targets = slices.Compact(targets)
	if len(targets) == 1 {
		return best, region
	}
	region.best, region.targets = best.best, targets
	return region, region
}

// All returns every window that matches a phrase, without the longest-match
// rule, sorted by start and then end. Overlapping and nested hits all come
// back. The guard uses it to find every occurrence of a protected phrase.
func (ix *Index) All(text string) []Hit {
	toks, ws := ix.windows(text)
	out := make([]Hit, len(ws))
	for i, w := range ws {
		out[i] = ix.hit(text, toks, w)
	}
	return out
}

func (ix *Index) hit(text string, toks []tok, w window) Hit {
	e := ix.entries[w.best.e]
	sp := content.Span{Start: toks[w.i].start, End: toks[w.j].end}
	return Hit{
		Span: sp, Anchor: text[sp.Start:sp.End], Targets: w.targets,
		Phrase: e.Text, Via: viaNames[w.best.via], Source: e.Source,
		Derived: e.Derived || w.best.via == viaOrder,
	}
}

// better reports whether match a is preferred to b for the same window: the
// stronger rule, then the preferred source, then the earlier phrase.
func (ix *Index) better(a, b raw) bool {
	return cmp.Or(
		cmp.Compare(a.via, b.via),
		cmp.Compare(ix.entries[a.e].rank, ix.entries[b.e].rank),
		cmp.Compare(a.e, b.e),
	) < 0
}

// windows finds every matching window, grouped, sorted by start and end.
func (ix *Index) windows(text string) ([]tok, []window) {
	toks, join := ix.tokens(text)
	raws := ix.scan(toks, join)
	if len(raws) == 0 {
		return toks, nil
	}
	slices.SortFunc(raws, func(a, b raw) int {
		return cmp.Or(cmp.Compare(a.i, b.i), cmp.Compare(a.j, b.j))
	})
	var ws []window
	for a := 0; a < len(raws); {
		b := a
		w := window{i: raws[a].i, j: raws[a].j, best: raws[a]}
		for b < len(raws) && raws[b].i == w.i && raws[b].j == w.j {
			if ix.better(raws[b], w.best) {
				w.best = raws[b]
			}
			w.targets = append(w.targets, ix.entries[raws[b].e].Target)
			b++
		}
		slices.Sort(w.targets)
		w.targets = slices.Compact(w.targets)
		ws = append(ws, w)
		a = b
	}
	return toks, ws
}

// tokens splits text into words and works out, for each pair of neighbours,
// whether one window may hold both (join[i] is about words i and i+1).
func (ix *Index) tokens(text string) ([]tok, []bool) {
	tt := textnorm.Tokenize(text)
	toks := make([]tok, len(tt))
	join := make([]bool, len(tt))
	for i, t := range tt {
		toks[i] = tok{norm: t.Norm, stem: stem(ix.a, text[t.Start:t.End]), stop: ix.a.IsStopword(t.Norm), start: t.Start, end: t.End}
		if i > 0 {
			join[i-1] = joinable(text[tt[i-1].End:t.Start])
		}
	}
	return toks, join
}

// joinable reports whether the text between two words lets them belong to
// one phrase: only spaces (not line breaks), hyphens and invisible format
// characters such as a soft hyphen. Any other punctuation ends a phrase.
func joinable(gap string) bool {
	for _, r := range gap {
		switch {
		case r == '\n' || r == '\r' || r == '\v' || r == '\f' || r == 0x85 || r == 0x2028 || r == 0x2029:
			return false
		case unicode.IsSpace(r), r == '-', r == 0x2010, r == 0x2011, unicode.Is(unicode.Cf, r):
		default:
			return false
		}
	}
	return true
}

// Segments splits text at every place a hit cannot cross (punctuation other
// than a hyphen, line breaks) and returns the parts that hold words, as
// written. A page title such as "Sardinien Urlaub: Tipps | Example Reisen"
// gives "Sardinien Urlaub", "Tipps" and "Example Reisen": the longest phrases
// of it that could ever be found in body text.
func Segments(text string) []string {
	toks := textnorm.Tokenize(text)
	var out []string
	for a := 0; a < len(toks); {
		b := a + 1
		for b < len(toks) && joinable(text[toks[b-1].End:toks[b].Start]) {
			b++
		}
		out = append(out, text[toks[a].Start:toks[b-1].End])
		a = b
	}
	return out
}

// scan collects every phrase that matches a window of toks, by every rule.
func (ix *Index) scan(toks []tok, join []bool) []raw {
	var out []raw
	emit := func(i, j int, ids []int32, via int) {
		for _, id := range ids {
			out = append(out, raw{i: i, j: j, e: id, via: via})
		}
	}
	fits := func(i, j int) bool {
		return (j == i || join[j-1]) && (ix.opt.MaxTokens <= 0 || j-i < ix.opt.MaxTokens)
	}

	for i := range toks {
		var e, s, c string
		liveE, liveS, liveC := true, true, true
		for j := i; j < len(toks) && fits(i, j) && (liveE || liveS || liveC); j++ {
			t := toks[j]
			if liveE {
				e = extend(e, t.norm, j == i)
				emit(i, j, ix.exact[e], viaExact)
				liveE = ix.exactPre[e]
			}
			if liveS {
				s = extend(s, t.stem, j == i)
				emit(i, j, ix.stem[s], viaStem)
				liveS = ix.stemPre[s]
			}
			if liveC {
				emit(i, j, ix.cstem[flatten(ix.a, c+t.stem)], viaStem)
				c += t.norm
				emit(i, j, ix.compact[c], viaCompact)
				liveC = hasPrefix(ix.compactKeys, c)
			}
		}
	}

	if ix.maxBag < 2 {
		return out
	}
	stems := make([]string, 0, ix.maxBag)
	sorted := make([]string, 0, ix.maxBag)
	for i := range toks {
		if toks[i].stop || !ix.bagStems[toks[i].stem] {
			continue
		}
		stems = append(stems[:0], toks[i].stem)
		gap := 0
		for j := i + 1; j < len(toks) && fits(i, j); j++ {
			t := toks[j]
			if t.stop {
				if gap++; gap > max(ix.opt.MaxGap, 0) {
					break
				}
				continue
			}
			if !ix.bagStems[t.stem] || len(stems) == ix.maxBag {
				break
			}
			gap = 0
			stems = append(stems, t.stem)
			sorted = append(sorted[:0], stems...)
			slices.Sort(sorted)
			emit(i, j, ix.bag[strings.Join(sorted, " ")], viaOrder)
		}
	}
	return out
}

// extend adds a word to a space-separated key; first starts a new key.
func extend(key, word string, first bool) string {
	if first {
		return word
	}
	return key + " " + word
}

// addPrefixes adds every word-boundary prefix of a space-separated key,
// the key itself included.
func addPrefixes(set map[string]bool, key string) {
	for i := range len(key) {
		if key[i] == ' ' {
			set[key[:i]] = true
		}
	}
	set[key] = true
}

// hasPrefix reports whether any of the sorted keys starts with p.
func hasPrefix(sorted []string, p string) bool {
	i := sort.SearchStrings(sorted, p)
	return i < len(sorted) && strings.HasPrefix(sorted[i], p)
}

func sortedKeys(m map[string][]int32) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

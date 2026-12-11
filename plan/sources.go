package plan

import (
	"cmp"
	"net/url"
	"slices"
	"strings"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
)

// The candidate source sets of the Optimizer (plan §6.2 B). The first four
// are the ones ILA §4 B lists; semantic is the plan's fifth, which finds
// sources for a topic that hardly appears anywhere else.
const (
	SetCluster      = "cluster"
	SetAdjacent     = "adjacent"
	SetParents      = "parents"
	SetTargetsLinks = "targets_links"
	SetSemantic     = "semantic"
)

// SourceSet is one set of candidate source pages.
type SourceSet struct {
	Name string `json:"name"`
	// Pages are page keys (content.Ref.String()), in the set's own order.
	Pages []string `json:"pages"`
}

// Scored is a page with a similarity score, from the caller's embedding
// search.
type Scored struct {
	Page  string  `json:"page"` // content.Ref.String()
	Score float64 `json:"score"`
}

// SourceOptions tune Sources.
type SourceOptions struct {
	// Home is the home page's canonical URL. Empty means the root of the
	// target's host.
	Home string
	// TopK keeps only the best TopK pages of the semantic set; 0 keeps all.
	TopK int
}

// Sources picks the pages the Optimizer searches for anchors to the target,
// as five named sets, always all five and in this order, so the report can
// name every set it checked, even an empty one (ILA coverage rule):
//
//   - cluster: pages whose URL is a mapping target in the target's cluster;
//   - adjacent: pages of the other clusters that have a link, in either
//     direction, between one of their pages and a page of the target's
//     cluster;
//   - parents: the target's URL path ancestors, nearest first, then the hub
//     pages (hubs of the target's cluster first), then the home page;
//   - targets_links: the pages the target page links to, in link order;
//   - semantic: the pages of similar, best score first.
//
// Clusters and hubs are taken from the mapping targets in the target's
// language and market. Pages are found by canonical URL; a link that names a
// document is resolved to that document's URL through pages. The target page
// itself is never a source. A page can be in several sets; Union merges them.
func Sources(target mapping.Target, snap *mapping.Snapshot, pages []*content.Page, similar []Scored, opt SourceOptions) []SourceSet {
	ix := newPageIndex(pages)
	self := target.URL
	selfKeys := map[string]bool{}
	for _, k := range ix.byURL[self] {
		selfKeys[k] = true
	}

	var group []mapping.Target
	clusterOf := map[string]string{}
	if snap != nil {
		for _, t := range snap.Targets {
			if t.Language == target.Language && t.Market == target.Market {
				group = append(group, t)
				if t.Cluster != "" {
					clusterOf[t.URL] = t.Cluster
				}
			}
		}
	}

	sets := make([]SourceSet, 0, 5)
	add := func(name string, urls []string) {
		s := SourceSet{Name: name, Pages: []string{}}
		for _, u := range urls {
			if u == self {
				continue
			}
			for _, k := range ix.byURL[u] {
				if !slices.Contains(s.Pages, k) {
					s.Pages = append(s.Pages, k)
				}
			}
		}
		sets = append(sets, s)
	}

	// cluster
	var urls []string
	if target.Cluster != "" {
		for _, t := range group {
			if t.Cluster == target.Cluster {
				urls = append(urls, t.URL)
			}
		}
	}
	add(SetCluster, urls)

	// adjacent
	urls = nil
	if c := target.Cluster; c != "" {
		adjacent := map[string]bool{}
		for _, p := range ix.pages {
			from := clusterOf[p.URL]
			for _, l := range p.Links {
				to := clusterOf[ix.resolve(l)]
				switch {
				case from == c && to != "" && to != c:
					adjacent[to] = true
				case to == c && from != "" && from != c:
					adjacent[from] = true
				}
			}
		}
		for _, t := range group {
			if adjacent[t.Cluster] {
				urls = append(urls, t.URL)
			}
		}
		slices.SortStableFunc(urls, func(a, b string) int { return cmp.Compare(clusterOf[a], clusterOf[b]) })
	}
	add(SetAdjacent, urls)

	// parents, hubs, home
	urls = ancestors(self)
	var otherHubs []string
	for _, t := range group {
		if t.Role != "hub" {
			continue
		}
		if target.Cluster != "" && t.Cluster == target.Cluster {
			urls = append(urls, t.URL)
		} else {
			otherHubs = append(otherHubs, t.URL)
		}
	}
	urls = append(urls, otherHubs...)
	if home := homeOf(self, opt.Home); home != "" {
		urls = append(urls, home)
	}
	add(SetParents, urls)

	// the target's own links
	urls = nil
	for _, k := range ix.byURL[self] {
		for _, l := range ix.byKey[k].Links {
			if u := ix.resolve(l); u != "" {
				urls = append(urls, u)
			}
		}
	}
	add(SetTargetsLinks, urls)

	// semantic
	ranked := slices.Clone(similar)
	slices.SortStableFunc(ranked, func(a, b Scored) int { return cmp.Compare(b.Score, a.Score) })
	sem := SourceSet{Name: SetSemantic, Pages: []string{}}
	for _, s := range ranked {
		if opt.TopK > 0 && len(sem.Pages) == opt.TopK {
			break
		}
		if s.Page != "" && !selfKeys[s.Page] && !slices.Contains(sem.Pages, s.Page) {
			sem.Pages = append(sem.Pages, s.Page)
		}
	}
	return append(sets, sem)
}

// Union returns every page of the sets once, in the order the sets name them.
func Union(sets []SourceSet) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range sets {
		for _, p := range s.Pages {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// pageIndex finds pages by URL and resolves link targets to URLs.
type pageIndex struct {
	pages  []*content.Page // sorted by key
	byKey  map[string]*content.Page
	byURL  map[string][]string // canonical URL → page keys
	docURL map[string]string   // document → URL
}

func newPageIndex(pages []*content.Page) *pageIndex {
	ix := &pageIndex{byKey: map[string]*content.Page{}, byURL: map[string][]string{}, docURL: map[string]string{}}
	for _, p := range pages {
		if p != nil {
			ix.pages = append(ix.pages, p)
		}
	}
	slices.SortFunc(ix.pages, func(a, b *content.Page) int { return cmp.Compare(a.Ref.String(), b.Ref.String()) })
	for _, p := range ix.pages {
		k := p.Ref.String()
		ix.byKey[k] = p
		if p.URL == "" {
			continue
		}
		ix.byURL[p.URL] = append(ix.byURL[p.URL], k)
		if d := p.Ref.Doc().String(); ix.docURL[d] == "" {
			ix.docURL[d] = p.URL
		}
	}
	return ix
}

// resolve returns the canonical URL a link points to, or "" when it names a
// document the index does not know.
func (ix *pageIndex) resolve(l content.Link) string {
	if doc, ok := strings.CutPrefix(l.Target, "doc:"); ok {
		return ix.docURL[doc]
	}
	if l.Target == "" && l.Doc != nil {
		return ix.docURL[l.Doc.Doc().String()]
	}
	return l.Target
}

// ancestors returns the URL path ancestors of u, nearest first, each with and
// without a trailing slash so either spelling of the site finds its page;
// the root comes last.
func ancestors(u string) []string {
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" {
		return nil
	}
	base := pu.Scheme + "://" + pu.Host
	path := strings.TrimSuffix(pu.Path, "/")
	var out []string
	for {
		i := strings.LastIndex(path, "/")
		if i < 0 {
			return out
		}
		path = path[:i]
		if path == "" {
			return append(out, base+"/")
		}
		out = append(out, base+path+"/", base+path)
	}
}

// homeOf is the given home page, or the root of u's host.
func homeOf(u, home string) string {
	if home != "" {
		if canon, err := mapping.CanonicalURL(home); err == nil {
			return canon
		}
		return home
	}
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" {
		return ""
	}
	return pu.Scheme + "://" + pu.Host + "/"
}

package plan

import (
	"slices"
	"testing"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
)

const site = "https://www.example.com"

func page(id, path string, links ...content.Link) *content.Page {
	return &content.Page{Ref: content.Ref{Collection: "pages", ID: id, Locale: "de"}, URL: site + path, Links: links}
}

func linkTo(path string) content.Link { return content.Link{Target: site + path} }

func key(id string) string { return "pages/" + id + "@de" }

func TestSources(t *testing.T) {
	snap := &mapping.Snapshot{Targets: []mapping.Target{
		{URL: site + "/sardinien-urlaub/", MainKeyword: "Sardinien Urlaub", Cluster: "sardinien", Role: "hub", Language: "de"},
		{URL: site + "/sardinien/straende/", MainKeyword: "Strände Sardinien", Cluster: "sardinien", Role: "spoke", Language: "de"},
		{URL: site + "/reiseblog/sardinien/sardinien-tipps/", MainKeyword: "Sardinien Tipps", Cluster: "sardinien", Role: "blog", Language: "de"},
		{URL: site + "/kreta-urlaub/", MainKeyword: "Kreta Urlaub", Cluster: "kreta", Role: "hub", Language: "de"},
		{URL: site + "/kreta/hotels/", MainKeyword: "Hotels Kreta", Cluster: "kreta", Language: "de"},
		{URL: site + "/rom/", MainKeyword: "Rom", Cluster: "rom", Language: "de"},
		{URL: site + "/toskana/", MainKeyword: "Toskana", Cluster: "toskana", Role: "hub", Language: "de"},
		{URL: site + "/en/sardinia-holidays/", MainKeyword: "Sardinia holidays", Cluster: "sardinien", Role: "hub", Language: "en"},
	}}
	snap.Seal()

	target := snap.Targets[slices.IndexFunc(snap.Targets, func(t mapping.Target) bool {
		return t.URL == site+"/reiseblog/sardinien/sardinien-tipps/"
	})]
	pages := []*content.Page{
		page("home", "/"),
		page("blog", "/reiseblog/"),
		page("blog-sardinien", "/reiseblog/sardinien/"),
		page("tipps", "/reiseblog/sardinien/sardinien-tipps/",
			content.Link{Type: content.LinkInternal, Target: content.DocTarget(content.Ref{Collection: "pages", ID: "rom"})},
			linkTo("/sardinien-urlaub/"),
			linkTo("/impressum/")),
		page("sardinien-urlaub", "/sardinien-urlaub/"),
		page("straende", "/sardinien/straende/"),
		page("kreta-urlaub", "/kreta-urlaub/"),
		page("kreta-hotels", "/kreta/hotels/", linkTo("/sardinien/straende/")),
		page("rom", "/rom/"),
		page("toskana", "/toskana/", linkTo("/kreta-urlaub/")),
		page("en-sardinia", "/en/sardinia-holidays/"),
		page("impressum", "/impressum/"),
		nil,
	}
	similar := []Scored{
		{Page: key("impressum"), Score: 0.4},
		{Page: key("straende"), Score: 0.9},
		{Page: key("tipps"), Score: 0.99}, // the target itself
		{Page: key("rom"), Score: 0.5},
	}
	sets := Sources(target, snap, pages, similar, SourceOptions{TopK: 2})

	want := []SourceSet{
		{Name: SetCluster, Pages: []string{key("sardinien-urlaub"), key("straende")}},
		// kreta links into the cluster, the target links to rom; toskana
		// only links to kreta, which is not adjacent enough.
		{Name: SetAdjacent, Pages: []string{key("kreta-urlaub"), key("kreta-hotels"), key("rom")}},
		{Name: SetParents, Pages: []string{
			key("blog-sardinien"), key("blog"), key("home"), // path ancestors, the root is the home page
			key("sardinien-urlaub"),             // hub of the cluster
			key("kreta-urlaub"), key("toskana"), // other hubs
		}},
		{Name: SetTargetsLinks, Pages: []string{key("rom"), key("sardinien-urlaub"), key("impressum")}},
		{Name: SetSemantic, Pages: []string{key("straende"), key("rom")}},
	}
	if len(sets) != len(want) {
		t.Fatalf("got %d sets: %+v", len(sets), sets)
	}
	for i := range want {
		if sets[i].Name != want[i].Name || !slices.Equal(sets[i].Pages, want[i].Pages) {
			t.Errorf("set %s\n got %v\nwant %v", want[i].Name, sets[i].Pages, want[i].Pages)
		}
	}

	union := Union(sets)
	wantUnion := []string{
		key("sardinien-urlaub"), key("straende"), key("kreta-urlaub"), key("kreta-hotels"), key("rom"),
		key("blog-sardinien"), key("blog"), key("home"), key("toskana"), key("impressum"),
	}
	if !slices.Equal(union, wantUnion) {
		t.Errorf("Union\n got %v\nwant %v", union, wantUnion)
	}
	if slices.Contains(union, key("tipps")) || slices.Contains(union, key("en-sardinia")) {
		t.Error("the target itself or a page of another language is a source")
	}
}

func TestSourcesWithoutClusterOrPages(t *testing.T) {
	target := mapping.Target{URL: site + "/rom/", MainKeyword: "Rom", Language: "de"}
	sets := Sources(target, nil, nil, nil, SourceOptions{Home: "https://WWW.example.com"})
	names := make([]string, len(sets))
	for i, s := range sets {
		names[i] = s.Name
		if s.Pages == nil || len(s.Pages) != 0 {
			t.Errorf("set %s = %#v, want an empty list", s.Name, s.Pages)
		}
	}
	if !slices.Equal(names, []string{SetCluster, SetAdjacent, SetParents, SetTargetsLinks, SetSemantic}) {
		t.Fatalf("sets %v", names)
	}
	if u := Union(sets); u == nil || len(u) != 0 {
		t.Errorf("Union = %#v", u)
	}

	home := page("start", "/")
	sets = Sources(target, nil, []*content.Page{home}, nil, SourceOptions{Home: "https://WWW.example.com"})
	if !slices.Equal(sets[2].Pages, []string{key("start")}) {
		t.Errorf("parents = %v", sets[2].Pages)
	}
}

func TestAncestors(t *testing.T) {
	tests := map[string][]string{
		site + "/a/b/c/": {site + "/a/b/", site + "/a/b", site + "/a/", site + "/a", site + "/"},
		site + "/a/b":    {site + "/a/", site + "/a", site + "/"},
		site + "/":       nil,
		"kein url":       nil,
	}
	for in, want := range tests {
		if got := ancestors(in); !slices.Equal(got, want) {
			t.Errorf("ancestors(%q) = %v, want %v", in, got, want)
		}
	}
}

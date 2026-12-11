// Package ledger is the engine's memory: the content index, the proposals
// with their status history, the rejections a person made, and the log of
// runs (plan §5, D5, D9).
//
// The package holds the data and the rules for changing it, and does no I/O.
// Each part encodes to its own JSON document, so the caller decides where it
// lives; pay keeps them as files in the project's links workspace and writes
// them atomically:
//
//	Index  index.json      pages, paragraphs, links, sync state
//	Book   proposals.json  proposals, status history, rejections
//	Run    runs.jsonl      one line per run, appended
//
// All times are passed in by the caller: there is no clock here.
package ledger

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"time"

	"github.com/KLIXPERT-io/interlink/content"
)

// Format is the version of the JSON documents this package writes. Decoding
// a document with a higher version fails instead of losing fields.
const Format = 1

// Index is the content index: every page the source read, by Ref.String().
type Index struct {
	Format  int    `json:"format"`
	Project string `json:"project,omitempty"`
	// Snapshot is the mapping snapshot the last sync matched against.
	Snapshot string `json:"snapshot,omitempty"`
	// SyncedAt is when the last sync finished.
	SyncedAt time.Time `json:"synced_at"`
	// Since holds, per collection, the newest updatedAt the last sync saw:
	// the next sync reads only documents changed after it.
	Since map[string]time.Time     `json:"since,omitempty"`
	Pages map[string]*content.Page `json:"-"`
}

// NewIndex returns an empty index.
func NewIndex(project string) *Index {
	return &Index{Format: Format, Project: project, Since: map[string]time.Time{}, Pages: map[string]*content.Page{}}
}

type indexJSON struct {
	Format   int                  `json:"format"`
	Project  string               `json:"project,omitempty"`
	Snapshot string               `json:"snapshot,omitempty"`
	SyncedAt time.Time            `json:"synced_at"`
	Since    map[string]time.Time `json:"since,omitempty"`
	Pages    []*content.Page      `json:"pages"`
}

// MarshalJSON writes the pages as a list sorted by key, so the file is stable
// and diffs between two syncs show only what changed.
func (x *Index) MarshalJSON() ([]byte, error) {
	keys := slices.Sorted(maps.Keys(x.Pages))
	pages := make([]*content.Page, 0, len(keys))
	for _, k := range keys {
		pages = append(pages, x.Pages[k])
	}
	return json.Marshal(indexJSON{Format: Format, Project: x.Project, Snapshot: x.Snapshot,
		SyncedAt: x.SyncedAt, Since: x.Since, Pages: pages})
}

// UnmarshalJSON reads what MarshalJSON writes.
func (x *Index) UnmarshalJSON(b []byte) error {
	var v indexJSON
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if v.Format > Format {
		return fmt.Errorf("index format %d is newer than this build understands (%d)", v.Format, Format)
	}
	*x = Index{Format: Format, Project: v.Project, Snapshot: v.Snapshot, SyncedAt: v.SyncedAt,
		Since: v.Since, Pages: make(map[string]*content.Page, len(v.Pages))}
	if x.Since == nil {
		x.Since = map[string]time.Time{}
	}
	for _, p := range v.Pages {
		x.Pages[p.Ref.String()] = p
	}
	return nil
}

// Put stores a page, replacing the one with the same Ref, and reports whether
// the page is new or its hash changed.
func (x *Index) Put(p *content.Page) (changed bool) {
	k := p.Ref.String()
	old, ok := x.Pages[k]
	x.Pages[k] = p
	return !ok || old.Hash != p.Hash
}

// Remove drops a page; it reports whether the page was there.
func (x *Index) Remove(r content.Ref) bool {
	k := r.String()
	_, ok := x.Pages[k]
	delete(x.Pages, k)
	return ok
}

// Get returns the page stored under r, or nil.
func (x *Index) Get(r content.Ref) *content.Page { return x.Pages[r.String()] }

// List returns the pages sorted by key.
func (x *Index) List() []*content.Page {
	keys := slices.Sorted(maps.Keys(x.Pages))
	out := make([]*content.Page, 0, len(keys))
	for _, k := range keys {
		out = append(out, x.Pages[k])
	}
	return out
}

// ByURL maps each page's canonical URL to the page. Pages without a URL are
// left out; when two pages claim one URL (two locales on one path), the first
// by key wins.
func (x *Index) ByURL() map[string]*content.Page {
	out := map[string]*content.Page{}
	for _, p := range x.List() {
		if p.URL == "" {
			continue
		}
		if _, ok := out[p.URL]; !ok {
			out[p.URL] = p
		}
	}
	return out
}

// ByDoc maps each document (without locale) to its URL, so an internal link
// can be normalised to the same key as a custom one (plan D7).
func (x *Index) ByDoc() map[string]string {
	out := map[string]string{}
	for _, p := range x.List() {
		k := p.Ref.Doc().String()
		if _, ok := out[k]; !ok && p.URL != "" {
			out[k] = p.URL
		}
	}
	return out
}

// DecodeIndex reads an index document.
func DecodeIndex(r io.Reader) (*Index, error) {
	var x Index
	if err := json.NewDecoder(r).Decode(&x); err != nil {
		return nil, fmt.Errorf("read index: %w", err)
	}
	return &x, nil
}

// Encode writes v as indented JSON with a trailing newline.
func Encode(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

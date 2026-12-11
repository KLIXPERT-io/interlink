// Package mapping reads, checks, versions and compares the keyword mapping: the
// list that assigns each target page its main keyword, further keywords,
// anchor variants and cluster.
//
// The mapping is input. This package never changes what the team decided; it
// reports what is wrong or doubtful and freezes an accepted import into an
// immutable Snapshot whose ID is derived from its content, so importing the
// same sheet twice gives the same ID and every proposal can name the exact
// mapping it was made from.
//
// The file format is specified in docs/INPUT-FORMATS.md.
package mapping

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"
)

// FormatVersion is the version of the snapshot JSON written by Encode.
const FormatVersion = 1

// Roles a target can have in its cluster.
var Roles = []string{"hub", "spoke", "offer", "blog", "other"}

// Statuses a target can have. A paused target receives no new links but its
// keywords stay protected and still take part in conflict checks.
var Statuses = []string{"active", "paused"}

// MaxSEOKeywords is the most optimisation keywords per page, main keyword
// included (Keyword-Mapping concept, automatic checks).
const MaxSEOKeywords = 4

// Target is one row of the mapping: one page and the phrases assigned to it.
type Target struct {
	ID           string   `json:"id,omitempty"`
	URL          string   `json:"url"`
	MainKeyword  string   `json:"main_keyword"`
	Keywords     []string `json:"keywords,omitempty"`
	LinkVariants []string `json:"link_variants,omitempty"`
	NeverAnchor  []string `json:"never_anchor,omitempty"`
	Protected    []string `json:"protected,omitempty"`
	Cluster      string   `json:"cluster,omitempty"`
	Role         string   `json:"role,omitempty"`
	// Priority is 1 (highest) to 5. nil means not set, never 0.
	Priority *int   `json:"priority,omitempty"`
	Language string `json:"language"`
	Market   string `json:"market,omitempty"`
	Status   string `json:"status"`
	// Notes and Row are for people reading reports. They are not part of the
	// snapshot's identity: editing a note does not make a new mapping.
	Notes string `json:"notes,omitempty"`
	Row   int    `json:"row,omitempty"`
}

// SEOPhrases is the main keyword followed by the further keywords.
func (t Target) SEOPhrases() []string {
	out := make([]string, 0, 1+len(t.Keywords))
	if t.MainKeyword != "" {
		out = append(out, t.MainKeyword)
	}
	return append(out, t.Keywords...)
}

// Anchors is every phrase that may link to this target: the SEO phrases and
// the link variants.
func (t Target) Anchors() []string {
	return append(t.SEOPhrases(), t.LinkVariants...)
}

// Snapshot is one accepted import of the mapping.
type Snapshot struct {
	Format     int       `json:"format"`
	ID         string    `json:"id"`
	Hash       string    `json:"hash"`
	Project    string    `json:"project,omitempty"`
	Source     string    `json:"source,omitempty"`
	ImportedAt time.Time `json:"imported_at"`
	Targets    []Target  `json:"targets"`
}

// Seal sorts the targets by URL and computes the snapshot's hash and ID from
// its content.
func (s *Snapshot) Seal() {
	s.Format = FormatVersion
	sort.SliceStable(s.Targets, func(i, j int) bool { return s.Targets[i].URL < s.Targets[j].URL })
	s.Hash = contentHash(s.Targets)
	s.ID = "km-" + s.Hash[:12]
}

// contentHash hashes what the engine acts on. Row order, the order of phrases
// within a cell, notes and source row numbers do not change it.
func contentHash(targets []Target) string {
	type identity struct {
		URL, MainKeyword, Cluster, Role, Language, Market, Status, ID string
		Keywords, LinkVariants, NeverAnchor, Protected                []string
		Priority                                                      *int
	}
	ids := make([]identity, len(targets))
	for i, t := range targets {
		ids[i] = identity{
			URL: t.URL, MainKeyword: t.MainKeyword, Cluster: t.Cluster, Role: t.Role,
			Language: t.Language, Market: t.Market, Status: t.Status, ID: t.ID,
			Keywords: sorted(t.Keywords), LinkVariants: sorted(t.LinkVariants),
			NeverAnchor: sorted(t.NeverAnchor), Protected: sorted(t.Protected),
			Priority: t.Priority,
		}
	}
	slices.SortFunc(ids, func(a, b identity) int { return strings.Compare(a.URL, b.URL) })
	b, err := json.Marshal(ids)
	if err != nil {
		panic(err) // only strings, slices and *int: cannot fail
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

// Encode writes the snapshot as indented JSON.
func Encode(w io.Writer, s *Snapshot) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(s)
}

// Decode reads a snapshot written by Encode and checks that its content still
// matches its hash, so a hand-edited snapshot is refused instead of silently
// carrying a stale ID.
func Decode(r io.Reader) (*Snapshot, error) {
	var s Snapshot
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("mapping: decode snapshot: %w", err)
	}
	if s.Format != FormatVersion {
		return nil, fmt.Errorf("mapping: snapshot format %d, this version reads %d", s.Format, FormatVersion)
	}
	if got := contentHash(s.Targets); got != s.Hash {
		return nil, fmt.Errorf("mapping: snapshot %s was changed after it was written (hash mismatch); import the sheet again instead of editing the snapshot", s.ID)
	}
	return &s, nil
}

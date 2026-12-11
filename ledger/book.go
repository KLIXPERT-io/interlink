package ledger

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Book holds the proposals, the rejections and the engine's last write to
// each page. Rejections outlive their proposals: they are keyed by paragraph
// text, anchor and target, so a rejected suggestion is never made again until
// the paragraph changes (plan §5.3). A link the engine took back (reverted, or
// removed by an editor) is remembered the same way.
type Book struct {
	Format     int         `json:"format"`
	Proposals  []*Proposal `json:"proposals"`
	Rejections []Rejection `json:"rejections,omitempty"`
	// Writes is the version each page had right after the engine's last
	// write to it, by content.Ref.String(). A newer draft with exactly that
	// version is the engine's own, not an editor's work in progress.
	Writes map[string]Write `json:"writes,omitempty"`
}

// Write is a page version the engine produced.
type Write struct {
	// Version is the CMS's version marker as read back after the write
	// (Payload: updatedAt).
	Version string `json:"version"`
	// Hash identifies the document as read back; empty when the caller
	// does not compare content.
	Hash string    `json:"hash,omitempty"`
	At   time.Time `json:"at"`
}

// Rejection is a person's "no" to a link, remembered by what it was about.
type Rejection struct {
	ParagraphHash string    `json:"paragraph_hash"`
	Anchor        string    `json:"anchor"`
	Target        string    `json:"target"`
	Proposal      string    `json:"proposal,omitempty"`
	By            string    `json:"by,omitempty"`
	Note          string    `json:"note,omitempty"`
	At            time.Time `json:"at"`
}

// NewBook returns an empty book.
func NewBook() *Book { return &Book{Format: Format, Proposals: []*Proposal{}} }

// DecodeBook reads a proposals document.
func DecodeBook(r io.Reader) (*Book, error) {
	var b Book
	if err := json.NewDecoder(r).Decode(&b); err != nil {
		return nil, fmt.Errorf("read proposals: %w", err)
	}
	if b.Format > Format {
		return nil, fmt.Errorf("proposals format %d is newer than this build understands (%d)", b.Format, Format)
	}
	b.Format = Format
	if b.Proposals == nil {
		b.Proposals = []*Proposal{}
	}
	return &b, nil
}

// Get returns the proposal with the id, or nil.
func (b *Book) Get(id string) *Proposal {
	for _, p := range b.Proposals {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// Add records a new proposal in status proposed. A proposal with the same id
// that is already in the book is kept as it is, with its status and history;
// Add then returns that one and false. So rerunning a cycle never resets a
// decision a person already made.
func (b *Book) Add(p *Proposal, at time.Time) (*Proposal, bool) {
	if p.ID == "" {
		p.ID = NewID(p)
	}
	if old := b.Get(p.ID); old != nil {
		return old, false
	}
	p.Status = Proposed
	p.CreatedAt, p.UpdatedAt = at, at
	p.History = []Event{{At: at, Status: Proposed, By: "engine"}}
	b.Proposals = append(b.Proposals, p)
	return p, true
}

// Move changes a proposal's status. A rejection is also remembered.
func (b *Book) Move(id string, to Status, by, note string, at time.Time) (*Proposal, error) {
	p := b.Get(id)
	if p == nil {
		return nil, fmt.Errorf("no proposal %s", id)
	}
	if err := p.Move(to, by, note, at); err != nil {
		return p, err
	}
	if to == Rejected || to == Reverted {
		b.remember(p, by, note, at)
	}
	if to == Approved {
		b.forget(p)
	}
	return p, nil
}

func rejectionKey(paraHash, anchor, target string) [3]string {
	return [3]string{paraHash, textnorm.Key(anchor), target}
}

func (b *Book) remember(p *Proposal, by, note string, at time.Time) {
	k := rejectionKey(p.ParagraphHash, p.Anchor, p.Target.URL)
	for _, r := range b.Rejections {
		if rejectionKey(r.ParagraphHash, r.Anchor, r.Target) == k {
			return
		}
	}
	b.Rejections = append(b.Rejections, Rejection{ParagraphHash: p.ParagraphHash, Anchor: p.Anchor,
		Target: p.Target.URL, Proposal: p.ID, By: by, Note: note, At: at})
}

func (b *Book) forget(p *Proposal) {
	k := rejectionKey(p.ParagraphHash, p.Anchor, p.Target.URL)
	b.Rejections = slices.DeleteFunc(b.Rejections, func(r Rejection) bool {
		return rejectionKey(r.ParagraphHash, r.Anchor, r.Target) == k
	})
}

// Wrote records the version a page has after the engine wrote to it.
func (b *Book) Wrote(src content.Ref, w Write) {
	if b.Writes == nil {
		b.Writes = map[string]Write{}
	}
	b.Writes[src.String()] = w
}

// LastWrite returns the engine's last write to the page.
func (b *Book) LastWrite(src content.Ref) (Write, bool) {
	w, ok := b.Writes[src.String()]
	return w, ok
}

// Rejected reports whether a person rejected this anchor to this target in a
// paragraph with this exact text, or the engine took such a link back.
func (b *Book) Rejected(paraHash, anchor, target string) bool {
	k := rejectionKey(paraHash, anchor, target)
	for _, r := range b.Rejections {
		if rejectionKey(r.ParagraphHash, r.Anchor, r.Target) == k {
			return true
		}
	}
	return false
}

// Filter selects proposals.
type Filter struct {
	Statuses []Status
	Mode     string
	Source   string // Ref.String() of the source page
	Target   string // target URL
	Run      string
}

// List returns the proposals that match the filter, best rank first, then by
// id.
func (b *Book) List(f Filter) []*Proposal {
	var out []*Proposal
	for _, p := range b.Proposals {
		if len(f.Statuses) > 0 && !slices.Contains(f.Statuses, p.Status) {
			continue
		}
		if f.Mode != "" && p.Mode != f.Mode {
			continue
		}
		if f.Source != "" && p.Source.Ref.String() != f.Source {
			continue
		}
		if f.Target != "" && p.Target.URL != f.Target {
			continue
		}
		if f.Run != "" && p.Run != f.Run {
			continue
		}
		out = append(out, p)
	}
	slices.SortStableFunc(out, func(a, b *Proposal) int {
		ra, rb := a.Rank, b.Rank
		if ra == 0 {
			ra = 1 << 30
		}
		if rb == 0 {
			rb = 1 << 30
		}
		return cmp.Or(cmp.Compare(ra, rb), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Live returns the proposals whose link the engine put into the CMS and has
// not taken out again: the links it owns (plan §9).
func (b *Book) Live() []*Proposal {
	var out []*Proposal
	for _, p := range b.Proposals {
		if p.Status.Live() {
			out = append(out, p)
		}
	}
	return out
}

// Pending returns the open proposals for one paragraph of one page, so a
// cycle does not propose a second link where one already waits for review.
func (b *Book) Pending(src content.Ref, field, node string) []*Proposal {
	var out []*Proposal
	for _, p := range b.Proposals {
		if p.Status.Open() && p.Source.Ref == src && p.Field == field && p.Node == node {
			out = append(out, p)
		}
	}
	return out
}

// Owns reports whether the engine set a live link with this anchor to this
// target on the page: the link belongs to the engine and may be maintained.
func (b *Book) Owns(src content.Ref, anchor, target string) *Proposal {
	k := textnorm.Key(anchor)
	for _, p := range b.Live() {
		if p.Source.Ref == src && p.Target.URL == target && textnorm.Key(p.Anchor) == k {
			return p
		}
	}
	return nil
}

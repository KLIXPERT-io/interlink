package ledger

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/guard"
	"github.com/KLIXPERT-io/interlink/judge"
	"github.com/KLIXPERT-io/interlink/signals"
)

// Status is where a proposal is in its life (plan §5.3).
type Status string

// The statuses.
const (
	Proposed  Status = "proposed"
	Approved  Status = "approved"
	Rejected  Status = "rejected"
	Drafted   Status = "drafted"
	Published Status = "published"
	Verified  Status = "verified"
	Stale     Status = "stale"
	Reverted  Status = "reverted"
)

// Statuses lists every status in life order.
var Statuses = []Status{Proposed, Approved, Rejected, Drafted, Published, Verified, Stale, Reverted}

// transitions are the allowed moves. A rejected proposal can still be
// approved by a person who changes their mind; a stale one can be revived
// when a re-check finds it unchanged. Reverted is final.
var transitions = map[Status][]Status{
	Proposed:  {Approved, Rejected, Stale},
	Approved:  {Drafted, Published, Rejected, Stale},
	Rejected:  {Approved},
	Drafted:   {Published, Reverted, Stale},
	Published: {Verified, Reverted},
	Verified:  {Verified, Reverted},
	Stale:     {Proposed, Rejected},
	Reverted:  {},
}

// CanMove reports whether a proposal may go from one status to another.
func CanMove(from, to Status) bool { return slices.Contains(transitions[from], to) }

// Live reports whether the status means the engine's link is in the CMS:
// written as a draft, published or verified.
func (s Status) Live() bool { return s == Drafted || s == Published || s == Verified }

// Open reports whether the proposal still waits for a decision.
func (s Status) Open() bool { return s == Proposed || s == Approved }

// Modes.
const (
	ModeBasics   = "basics"
	ModeOptimize = "optimize"
)

// Target is the page a proposal links to.
type Target struct {
	// URL is the mapping target's canonical URL: its identity.
	URL         string       `json:"url"`
	ID          string       `json:"id,omitempty"`
	MainKeyword string       `json:"main_keyword,omitempty"`
	Doc         *content.Ref `json:"doc,omitempty"`
}

// Source is the page a proposal edits.
type Source struct {
	Ref   content.Ref `json:"ref"`
	URL   string      `json:"url,omitempty"`
	Title string      `json:"title,omitempty"`
}

// Match records how the matcher found the anchor.
type Match struct {
	// Phrase is the mapping phrase (or paraphrase) that matched.
	Phrase string `json:"phrase"`
	// Via is exact, compact, stem or order: which normalisation matched.
	Via string `json:"via"`
	// Source is main_keyword, keyword, link_variant or paraphrase.
	Source string `json:"source,omitempty"`
	// Derived is true when the match needed a rule beyond the mapping's own
	// phrases (word order, a paraphrase); derived matches need a higher score.
	Derived bool `json:"derived,omitempty"`
}

// Insert is the text a priority-2 proposal adds to the paragraph.
type Insert struct {
	// At is the byte offset in Original where Text goes.
	At   int    `json:"at"`
	Text string `json:"text"`
}

// Applied is what the writer did with a proposal.
type Applied struct {
	// LinkNode is the path of the link node the engine inserted.
	LinkNode    string     `json:"link_node,omitempty"`
	DraftAt     *time.Time `json:"draft_at,omitempty"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	VerifiedAt  *time.Time `json:"verified_at,omitempty"`
	RevertedAt  *time.Time `json:"reverted_at,omitempty"`
	// Backups are the files the writer saved before each write.
	Backups []string `json:"backups,omitempty"`
	// Version is the document's updatedAt right after the engine's last
	// write. While the newest version still carries it, the pending draft
	// is the engine's own and holds nobody else's work, so it may be
	// published or written again.
	Version string `json:"version,omitempty"`
}

// Event is one status change.
type Event struct {
	At     time.Time `json:"at"`
	Status Status    `json:"status"`
	By     string    `json:"by,omitempty"`
	Note   string    `json:"note,omitempty"`
}

// Proposal is one suggested link, with everything a reviewer needs and
// everything the writer needs to apply it (plan §5.3, ILA §6).
type Proposal struct {
	ID       string `json:"id"`
	Mode     string `json:"mode"`
	Priority int    `json:"priority"`
	Rank     int    `json:"rank,omitempty"`
	Snapshot string `json:"snapshot"`
	Run      string `json:"run,omitempty"`

	Target Target `json:"target"`
	Source Source `json:"source"`

	// Field and Node address the paragraph.
	Field         string `json:"field"`
	Node          string `json:"node"`
	ParagraphHash string `json:"paragraph_hash"`
	// Span is the anchor's byte range in Original (priority 1) or in
	// Proposed (priority 2).
	Span   content.Span `json:"span"`
	Anchor string       `json:"anchor"`
	// Original is the paragraph's text when the proposal was made.
	Original string `json:"original"`
	// Proposed is the new paragraph text, for priority 2 only.
	Proposed string  `json:"proposed,omitempty"`
	Insert   *Insert `json:"insert,omitempty"`

	Match    Match             `json:"match"`
	Checks   []guard.Check     `json:"checks,omitempty"`
	Verdict  *judge.Verdict    `json:"verdict,omitempty"`
	Evidence *signals.Evidence `json:"evidence,omitempty"`

	Status    Status    `json:"status"`
	Reviewer  string    `json:"reviewer,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	History   []Event   `json:"history,omitempty"`
	Applied   *Applied  `json:"applied,omitempty"`
}

// Band is the judge's band, or unjudged.
func (p *Proposal) Band() judge.Band {
	if p.Verdict == nil {
		return judge.Unjudged
	}
	return p.Verdict.Band
}

// Failed returns the rules the proposal failed.
func (p *Proposal) Failed() []guard.Check {
	var out []guard.Check
	for _, c := range p.Checks {
		if !c.Pass {
			out = append(out, c)
		}
	}
	return out
}

// NewID derives a proposal's id from what makes it the same proposal: the
// mode, the paragraph and its text, the anchor and where it sits, the target
// and, for priority 2, the inserted text. Running the same cycle twice on
// unchanged content gives the same ids.
func NewID(p *Proposal) string {
	parts := []string{p.Mode, fmt.Sprint(p.Priority), p.Source.Ref.String(), p.Field, p.Node,
		p.ParagraphHash, fmt.Sprint(p.Span.Start, ":", p.Span.End), p.Anchor, p.Target.URL}
	if p.Insert != nil {
		parts = append(parts, fmt.Sprint(p.Insert.At), p.Insert.Text)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "lp-" + hex.EncodeToString(sum[:5])
}

// Move changes the proposal's status and records the event.
func (p *Proposal) Move(to Status, by, note string, at time.Time) error {
	if !CanMove(p.Status, to) {
		return &MoveError{ID: p.ID, From: p.Status, To: to}
	}
	p.Status = to
	p.UpdatedAt = at
	if by != "" && (to == Approved || to == Rejected) {
		p.Reviewer = by
	}
	if note != "" {
		p.Note = note
	}
	p.History = append(p.History, Event{At: at, Status: to, By: by, Note: note})
	return nil
}

// MoveError is a status change the life cycle does not allow.
type MoveError struct {
	ID       string
	From, To Status
}

func (e *MoveError) Error() string {
	next := transitions[e.From]
	if len(next) == 0 {
		return fmt.Sprintf("proposal %s is %s, which is final", e.ID, e.From)
	}
	names := make([]string, len(next))
	for i, s := range next {
		names[i] = string(s)
	}
	return fmt.Sprintf("proposal %s is %s and cannot become %s (allowed next: %s)",
		e.ID, e.From, e.To, strings.Join(names, ", "))
}

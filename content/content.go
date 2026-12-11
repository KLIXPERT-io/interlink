// Package content holds the neutral types the engine works on: a page, its
// paragraphs and the links in them.
//
// A source (pay reads Payload; an HTML crawler could come later) turns a CMS
// document into a Page. Everything after that — matching, rule checks,
// judging, selection — sees only these types, never the CMS's own shapes. So
// the address of a paragraph is two opaque strings, Field and Node, that only
// the source interprets again when it writes.
//
// Offsets are byte offsets into Paragraph.Text, the same convention as
// textnorm.Token.
//
// Everything here is pure: no I/O, no clock, no environment.
package content

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// Ref identifies one CMS document in one locale.
type Ref struct {
	Collection string `json:"collection"`
	ID         string `json:"id"`
	Locale     string `json:"locale,omitempty"`
}

// String is "collection/id", with "@locale" when a locale is set. It is the
// key a page is stored under.
func (r Ref) String() string {
	s := r.Collection + "/" + r.ID
	if r.Locale != "" {
		s += "@" + r.Locale
	}
	return s
}

// Doc is the reference without its locale: links point to a document, not to
// one of its translations.
func (r Ref) Doc() Ref { return Ref{Collection: r.Collection, ID: r.ID} }

// IsZero reports whether the reference is unset.
func (r Ref) IsZero() bool { return r.Collection == "" && r.ID == "" }

// Kind is what a paragraph is in the document's structure. Headings are kept
// as context but never linked.
type Kind string

// The kinds of paragraph.
const (
	KindParagraph Kind = "paragraph"
	KindListItem  Kind = "listitem"
	KindQuote     Kind = "quote"
	KindHeading   Kind = "heading"
)

// Linkable reports whether a paragraph of this kind may receive a link.
func (k Kind) Linkable() bool { return k != KindHeading }

// Status is a document's publication state.
const (
	StatusPublished = "published"
	StatusDraft     = "draft"
)

// Page is one document in one locale, reduced to what the engine needs.
type Page struct {
	Ref Ref `json:"ref"`
	// URL is the page's public URL in canonical form (mapping.CanonicalURL).
	// Empty when the source could not work it out.
	URL   string `json:"url,omitempty"`
	Title string `json:"title,omitempty"`
	// H1 is the rendered main heading when known. A source that reads the CMS
	// leaves it empty until a live check fills it in; Title stands in.
	H1 string `json:"h1,omitempty"`
	// Status is published or draft: the state of the stored document.
	Status string `json:"status,omitempty"`
	// NewerDraft is true when the document has a saved draft newer than what
	// is published. The engine never writes into such a page: it would
	// overwrite an editor's work in progress.
	NewerDraft bool      `json:"newer_draft,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
	// Hash covers the editorial text and links, so an unchanged hash means
	// nothing the engine looks at changed.
	Hash string `json:"hash"`
	// Fields are the editorial rich-text field paths that were read.
	Fields     []string    `json:"fields,omitempty"`
	Paragraphs []Paragraph `json:"paragraphs"`
	Links      []Link      `json:"links,omitempty"`
}

// Paragraph is one block of text: a paragraph, list item, quote or heading.
type Paragraph struct {
	// Field is the path of the rich-text field in the document, as the source
	// writes it (for Payload: "content", "layout.2.richText").
	Field string `json:"field"`
	// Node is the path of the block inside the field's editor state, as the
	// source writes it (for Lexical: "root.children.3").
	Node string `json:"node"`
	Kind Kind   `json:"kind"`
	// Text is the plain text, inline line breaks as "\n".
	Text string `json:"text"`
	// Hash is ParagraphHash(Text). It keys rejections, so a paragraph that is
	// edited gets a fresh chance.
	Hash string `json:"hash"`
	// Pos is the paragraph's position in reading order on its page, from 0.
	Pos int `json:"pos"`
	// Linked are the spans of Text that are already inside a link.
	Linked []Span `json:"linked,omitempty"`
	// Runs are the spans of Text that come from one text node each, with
	// that node's formatting. A span that crosses two runs with different
	// formatting cannot be wrapped in a link without losing a format, so the
	// engine reports it instead of applying it.
	Runs []Run `json:"runs,omitempty"`
}

// Words is the number of words in the paragraph, for link-density budgets.
func (p Paragraph) Words() int { return len(strings.Fields(p.Text)) }

// Span is a byte range [Start, End) of a paragraph's text.
type Span struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Overlaps reports whether two spans share at least one byte.
func (s Span) Overlaps(o Span) bool { return s.Start < o.End && o.Start < s.End }

// Contains reports whether o lies entirely inside s.
func (s Span) Contains(o Span) bool { return s.Start <= o.Start && o.End <= s.End }

// Run is a span of text that comes from a single text node.
type Run struct {
	Span
	// Format is the source's formatting code for the node (Lexical: the
	// format bitmask). Equal values mean equal formatting.
	Format int `json:"format,omitempty"`
	// Node is the text node's path, relative to the paragraph's node.
	Node string `json:"node"`
}

// Uniform reports whether the span sp of the paragraph lies in runs that all
// share one format, so it can be wrapped in a link without losing formatting.
// A paragraph without runs counts as uniform.
func (p Paragraph) Uniform(sp Span) bool {
	format, seen := 0, false
	for _, r := range p.Runs {
		if !r.Overlaps(sp) {
			continue
		}
		if seen && r.Format != format {
			return false
		}
		format, seen = r.Format, true
	}
	return true
}

// InsideLink reports whether sp overlaps text that is already linked.
func (p Paragraph) InsideLink(sp Span) bool {
	for _, l := range p.Linked {
		if l.Overlaps(sp) {
			return true
		}
	}
	return false
}

// Link types, as Payload names them.
const (
	LinkInternal = "internal"
	LinkCustom   = "custom"
)

// Link is one link found on a page.
type Link struct {
	// Para is the index into Page.Paragraphs of the paragraph holding the
	// link, or -1 when the link sits outside a paragraph the engine reads.
	Para int `json:"para"`
	// Field and Node address the link node itself.
	Field string `json:"field"`
	Node  string `json:"node"`
	Span  Span   `json:"span"`
	// Anchor is the link's visible text.
	Anchor string `json:"anchor"`
	// Type is internal (points to a document) or custom (points to a URL).
	Type string `json:"type"`
	// Doc is the referenced document for an internal link.
	Doc *Ref `json:"doc,omitempty"`
	// URL is the href of a custom link as written, or the resolved URL of an
	// internal one when the source knows it.
	URL string `json:"url,omitempty"`
	// Target is the normalised target: the canonical URL when known, else
	// "doc:collection/id". Two links with the same Target are duplicates.
	Target string `json:"target"`
}

// DocTarget is the Target key of a link to a document whose URL is unknown.
func DocTarget(r Ref) string { return "doc:" + r.Doc().String() }

// ParagraphHash is the hash that identifies a paragraph's text.
func ParagraphHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// LinksTo reports whether the page has any link whose Target is target.
func (p *Page) LinksTo(target string) bool {
	for _, l := range p.Links {
		if l.Target == target {
			return true
		}
	}
	return false
}

// Words is the number of words in the page's linkable paragraphs.
func (p *Page) Words() int {
	n := 0
	for _, para := range p.Paragraphs {
		if para.Kind.Linkable() {
			n += para.Words()
		}
	}
	return n
}

// Seal computes the page hash from its paragraphs and links. A source calls
// it after filling the page.
func (p *Page) Seal() {
	h := sha256.New()
	for _, para := range p.Paragraphs {
		h.Write([]byte(para.Field + "\x00" + para.Node + "\x00" + string(para.Kind) + "\x00" + para.Text + "\x01"))
	}
	for _, l := range p.Links {
		h.Write([]byte(l.Node + "\x00" + l.Anchor + "\x00" + l.Target + "\x01"))
	}
	p.Hash = hex.EncodeToString(h.Sum(nil)[:8])
}

// Window returns the paragraph's text together with its neighbours, the
// context a model reads to judge a phrase. It takes up to before paragraphs
// before and after paragraphs after index i, headings included.
func (p *Page) Window(i, before, after int) string {
	lo, hi := max(i-before, 0), min(i+after+1, len(p.Paragraphs))
	parts := make([]string, 0, hi-lo)
	for _, para := range p.Paragraphs[lo:hi] {
		parts = append(parts, para.Text)
	}
	return strings.Join(parts, "\n")
}

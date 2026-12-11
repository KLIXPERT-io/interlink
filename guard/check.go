package guard

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/KLIXPERT-io/interlink/content"
	"github.com/KLIXPERT-io/interlink/mapping"
	"github.com/KLIXPERT-io/interlink/match"
	"github.com/KLIXPERT-io/interlink/textnorm"
)

// Rules are the per-candidate rules Evaluate runs, in the order it runs and
// reports them. The order follows plan §6.1 step 3: where the words sit
// first, then the pages, then the target, then the history. The budget rules
// are not here; they need the whole set of candidates (package plan).
var Rules = []Reason{
	InsideLink, NotEditorial, SelfLink, AlreadyLinked, Protected, NeverAnchor, Ambiguous,
	TargetPaused, TargetNotOK, ExcludedSource, ExcludedTarget, PendingDraft, RejectedBefore, MixedFormat,
}

// TargetState is what the last live check of the target page found. The zero
// value means no check ran; that passes, because the live check runs only for
// pages a proposal touches (plan D2) and the result is checked again before
// anything is applied.
type TargetState struct {
	// Checked is true when a live check ran.
	Checked bool `json:"checked"`
	// OK is true when the target answered 200, is indexable and is its own
	// canonical.
	OK bool `json:"ok"`
	// Detail says what was wrong, e.g. "301 to /sardinien/".
	Detail string `json:"detail,omitempty"`
}

// Input is one candidate link with everything the rules need.
type Input struct {
	// Analyzer is the language's analyzer, for never_anchor. When nil, the
	// target's language is used.
	Analyzer *textnorm.Analyzer
	// Source is the page that would get the link.
	Source *content.Page
	// Para is the index of the paragraph in Source.Paragraphs.
	Para int
	// Hit is what the matcher found: span, anchor and targets.
	Hit match.Hit
	// Target is the mapping entry the link would point to; its URL is the
	// target's identity.
	Target mapping.Target
	// TargetPage is the target's page in the content index, nil when it is
	// not indexed. It lets the rules see the target as a document, not only
	// as a URL (internal links point to documents, plan D7).
	TargetPage *content.Page
	// Docs maps each document (content.Ref.Doc().String()) to its canonical
	// URL, as ledger.Index.ByDoc returns it. It catches a source or a link
	// that names the target by document. May be nil.
	Docs map[string]string
	// State is the target's last live check.
	State TargetState
	// Protector holds the source page's protected phrases; nil protects
	// nothing.
	Protector *Protector
	// Exclusions are the project's exclusions; nil excludes nothing.
	Exclusions *Exclusions
	// Rejected is true when the ledger remembers that a person rejected this
	// paragraph hash, anchor and target.
	Rejected bool
}

// Evaluate runs every rule of Rules on the candidate and returns one Check
// per rule, in that order. A failed check says why in Detail. Every rule runs
// even after one fails, so the review sheet shows all reasons at once.
func Evaluate(in Input) []Check {
	e := eval{Input: in, src: in.Source}
	if e.src == nil {
		e.src = &content.Page{}
	}
	if in.Para >= 0 && in.Para < len(e.src.Paragraphs) {
		e.para, e.hasPara = e.src.Paragraphs[in.Para], true
	}
	rules := map[Reason]func() string{
		InsideLink:     e.insideLink,
		NotEditorial:   e.notEditorial,
		SelfLink:       e.selfLink,
		AlreadyLinked:  e.alreadyLinked,
		Protected:      e.protected,
		NeverAnchor:    e.neverAnchor,
		Ambiguous:      e.ambiguous,
		TargetPaused:   e.targetPaused,
		TargetNotOK:    e.targetNotOK,
		ExcludedSource: e.excludedSource,
		ExcludedTarget: e.excludedTarget,
		PendingDraft:   e.pendingDraft,
		RejectedBefore: e.rejectedBefore,
		MixedFormat:    e.mixedFormat,
	}
	out := make([]Check, len(Rules))
	for i, r := range Rules {
		detail := rules[r]()
		out[i] = Check{Rule: r, Pass: detail == "", Detail: detail}
	}
	return out
}

// Passed reports whether every check passed.
func Passed(checks []Check) bool {
	_, failed := FirstFailure(checks)
	return !failed
}

// FirstFailure returns the first failed check, in the order of the checks.
func FirstFailure(checks []Check) (Check, bool) {
	for _, c := range checks {
		if !c.Pass {
			return c, true
		}
	}
	return Check{}, false
}

// eval runs the rules for one Input. Each rule returns "" when it passes and
// the reason when it fails.
type eval struct {
	Input
	src     *content.Page
	para    content.Paragraph
	hasPara bool
}

func (e eval) missing() string {
	return fmt.Sprintf("the source page has no paragraph %d", e.Para)
}

func (e eval) insideLink() string {
	if !e.hasPara {
		return e.missing()
	}
	if !e.para.InsideLink(e.Hit.Span) {
		return ""
	}
	for _, l := range e.src.Links {
		if l.Para == e.Para && l.Span.Overlaps(e.Hit.Span) {
			return fmt.Sprintf("the words are inside the link %q to %s", l.Anchor, l.Target)
		}
	}
	return "the words are inside an existing link"
}

func (e eval) notEditorial() string {
	switch {
	case !e.hasPara:
		return e.missing()
	case !e.para.Kind.Linkable():
		return fmt.Sprintf("the paragraph is a %s, which is never linked", e.para.Kind)
	}
	return ""
}

func (e eval) selfLink() string {
	target := e.Target.URL
	switch {
	case target == "":
		return ""
	case e.src.URL == target:
		return "the source page is the target page"
	case e.TargetPage != nil && !e.src.Ref.IsZero() && e.TargetPage.Ref.Doc() == e.src.Ref.Doc():
		return "the source document is the target document"
	case !e.src.Ref.IsZero() && e.Docs[e.src.Ref.Doc().String()] == target:
		return "the source document's URL is the target URL"
	}
	return ""
}

// targetDocs are the document keys that stand for the target: the target
// page's document and every document whose URL is the target URL.
func (e eval) targetDocs() map[string]bool {
	docs := map[string]bool{}
	if e.TargetPage != nil && !e.TargetPage.Ref.IsZero() {
		docs[e.TargetPage.Ref.Doc().String()] = true
	}
	for doc, u := range e.Docs {
		if u != "" && u == e.Target.URL {
			docs[doc] = true
		}
	}
	return docs
}

func (e eval) alreadyLinked() string {
	if e.Target.URL == "" {
		return ""
	}
	docs := e.targetDocs()
	for _, l := range e.src.Links {
		doc, isDoc := strings.CutPrefix(l.Target, "doc:")
		if l.Target == e.Target.URL || (isDoc && docs[doc]) || (l.Doc != nil && docs[l.Doc.Doc().String()]) {
			return fmt.Sprintf("the page already links to the target with %q", l.Anchor)
		}
	}
	return ""
}

func (e eval) protected() string {
	if !e.hasPara {
		return e.missing()
	}
	pp, ok := e.Protector.cover(e.para.Text, e.Hit.Span)
	if !ok {
		return ""
	}
	return fmt.Sprintf("the words overlap the protected phrase %q (%s)", pp.Phrase, pp.Reason)
}

// neverAnchor fails when the anchor is a never_anchor phrase of the target in
// any spelling the matcher accepts, and also when the anchor sits inside an
// occurrence of one: with never_anchor "Hotel Rom", the "Rom" of "im Hotel
// Rom" must not link to the city page either.
func (e eval) neverAnchor() string {
	if len(e.Target.NeverAnchor) == 0 {
		return ""
	}
	a := e.Analyzer
	if a == nil {
		var err error
		if a, err = textnorm.For(e.Target.Language); err != nil {
			return e.neverAnchorByKey()
		}
	}
	phrases := make([]match.Phrase, len(e.Target.NeverAnchor))
	for i, n := range e.Target.NeverAnchor {
		if match.Same(a, e.Hit.Anchor, n) {
			return fmt.Sprintf("the mapping forbids %q as an anchor for this target", n)
		}
		phrases[i] = match.Phrase{Text: n, Target: strconv.Itoa(i)}
	}
	if !e.hasPara {
		return ""
	}
	for _, h := range match.New(a, phrases, match.Options{}).All(e.para.Text) {
		if h.Span.Overlaps(e.Hit.Span) {
			return fmt.Sprintf("the words are part of %q, which the mapping forbids as an anchor for this target", h.Anchor)
		}
	}
	return ""
}

// neverAnchorByKey is the fallback without an analyzer: plain folded words.
func (e eval) neverAnchorByKey() string {
	k := textnorm.Key(e.Hit.Anchor)
	for _, n := range e.Target.NeverAnchor {
		if textnorm.Key(n) == k {
			return fmt.Sprintf("the mapping forbids %q as an anchor for this target", n)
		}
	}
	return ""
}

func (e eval) ambiguous() string {
	if len(e.Hit.Targets) > 1 {
		return fmt.Sprintf("the words point to %d targets: %s", len(e.Hit.Targets), strings.Join(e.Hit.Targets, ", "))
	}
	return ""
}

// targetPaused treats an empty status as active, the importer's default.
func (e eval) targetPaused() string {
	if s := e.Target.Status; s != "" && s != "active" {
		return fmt.Sprintf("the target is %s in the mapping", s)
	}
	return ""
}

func (e eval) targetNotOK() string {
	switch {
	case !e.State.Checked || e.State.OK:
		return ""
	case e.State.Detail != "":
		return "the last live check of the target failed: " + e.State.Detail
	}
	return "the last live check of the target failed"
}

func (e eval) excludedSource() string {
	if ok, why := e.Exclusions.Source(e.src.URL); ok {
		return "the source page is excluded by " + why
	}
	return ""
}

func (e eval) excludedTarget() string {
	if ok, why := e.Exclusions.Target(e.Target.URL); ok {
		return "the target page is excluded by " + why
	}
	return ""
}

func (e eval) pendingDraft() string {
	if e.src.NewerDraft {
		return "the page has an unpublished draft newer than the published version"
	}
	return ""
}

func (e eval) rejectedBefore() string {
	if e.Rejected {
		return "a person rejected this anchor and target in this paragraph before"
	}
	return ""
}

func (e eval) mixedFormat() string {
	switch {
	case !e.hasPara:
		return e.missing()
	case !e.para.Uniform(e.Hit.Span):
		return "the words cross text with different formatting"
	}
	return ""
}

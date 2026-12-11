package guard

// Reason is the code of a rule. A failed Check carries the reason code of the
// rule it failed, so every skipped candidate says why it was skipped.
type Reason string

// The rules a candidate link must pass (plan §6.1 step 3, ILA §2, §4 C, §5).
const (
	// InsideLink: the span is already inside a link.
	InsideLink Reason = "inside_link"
	// NotEditorial: the paragraph is a heading or another block that is
	// never linked.
	NotEditorial Reason = "not_editorial"
	// SelfLink: the source page is the target page.
	SelfLink Reason = "self_link"
	// AlreadyLinked: the source page already links to the target anywhere
	// in its editorial content. Never a second link.
	AlreadyLinked Reason = "already_linked"
	// Protected: the span overlaps a protected phrase of the source page.
	Protected Reason = "protected"
	// NeverAnchor: the mapping says this phrase must not link to the target.
	NeverAnchor Reason = "never_anchor"
	// Ambiguous: the phrase belongs to more than one target.
	Ambiguous Reason = "ambiguous"
	// TargetPaused: the target's mapping status is not active.
	TargetPaused Reason = "target_paused"
	// TargetNotOK: the target page is not live, not indexable or not
	// canonical, as far as the last check knows.
	TargetNotOK Reason = "target_not_ok"
	// ExcludedSource: the source page is on the exclusion list as a source.
	ExcludedSource Reason = "excluded_source"
	// ExcludedTarget: the target page is on the exclusion list as a target.
	ExcludedTarget Reason = "excluded_target"
	// PendingDraft: the source document has a draft newer than what is
	// published; writing would overwrite an editor's work in progress.
	PendingDraft Reason = "pending_draft"
	// RejectedBefore: a person rejected the same paragraph, anchor and
	// target before, and the paragraph has not changed since.
	RejectedBefore Reason = "rejected_before"
	// MixedFormat: the span crosses text with different formatting and
	// cannot be wrapped in one link without losing a format.
	MixedFormat Reason = "mixed_format"

	// The budget rules are applied when proposals are selected (package
	// plan), not per candidate, but share the reason vocabulary.

	// BudgetPage: the source page reached its new-link budget this cycle.
	BudgetPage Reason = "budget_page"
	// BudgetParagraph: the paragraph already gets a link this cycle.
	BudgetParagraph Reason = "budget_paragraph"
	// BudgetTarget: the target reached its new-link budget this cycle.
	BudgetTarget Reason = "budget_target"
	// Density: the page would exceed its links per 100 words.
	Density Reason = "density"
	// LaterOccurrence: an earlier occurrence on the same page links the
	// same target; only the first eligible one is proposed.
	LaterOccurrence Reason = "later_occurrence"
	// JudgeRejected: the models judged the meaning in context not to fit.
	JudgeRejected Reason = "judge_rejected"
)

// Check is the outcome of one rule for one candidate.
type Check struct {
	Rule   Reason `json:"rule"`
	Pass   bool   `json:"pass"`
	Detail string `json:"detail,omitempty"`
}

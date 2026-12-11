package judge

// Band is what the judge decided for a candidate.
type Band string

// The bands. What accept means is the mode's business: in basics --auto an
// accepted proposal is applied; everywhere else a person reviews it.
const (
	Accept Band = "accept"
	Review Band = "review"
	Reject Band = "reject"
	// Unjudged: no model ran (rules-only run, or the backends are off).
	Unjudged Band = "unjudged"
)

// The stages of the cascade, as Score.Stage names them.
const (
	StageRerank = "rerank"
	StageDecide = "decide"
)

// Score is one model answer that went into a verdict.
type Score struct {
	// Stage is rerank or decide.
	Stage string `json:"stage"`
	// Model is the backend's model id, version included.
	Model string `json:"model"`
	// Question names the decider question; empty for the reranker.
	Question string  `json:"question,omitempty"`
	Value    float64 `json:"value"`
	// Declined is true when the model gave no usable answer (a Decider's
	// NaN). Value is 0 then and means nothing: JSON cannot carry NaN, and a
	// proposal must stay encodable.
	Declined bool `json:"declined,omitempty"`
	// Cached is true when the value came from the cache, not a model call.
	Cached bool `json:"cached,omitempty"`
}

// Verdict is the judge's decision for one candidate.
type Verdict struct {
	Band Band `json:"band"`
	// P is the final probability that the link fits: the decider's when it
	// ran, else the reranker's score. It is never NaN: when the decider
	// declined every question, P falls back to the reranker's score, and to
	// 0 when no model gave an answer.
	P      float64 `json:"p"`
	Scores []Score `json:"scores,omitempty"`
}

// Raw is every model answer gathered for one candidate, before thresholds
// turn them into a verdict. Keeping them apart lets eval try other
// thresholds on the same answers without calling a model again.
type Raw struct {
	// Rerank is the reranker's score; nil when no reranker ran.
	Rerank *Score `json:"rerank,omitempty"`
	// Decide holds the decider's answers in question order; nil when the
	// decider did not run.
	Decide []Score `json:"decide,omitempty"`
}

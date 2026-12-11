package signals

// Evidence is the Search Console data attached to a proposal. A missing value
// stays missing (nil), never 0, so "no data" and "no clicks" stay apart.
type Evidence struct {
	// Source names where the numbers came from: a file name or "gsc-cli".
	Source string `json:"source"`
	// Period is the date range the numbers cover, "2026-11-01..2026-11-30".
	Period string `json:"period,omitempty"`
	// Date is when the data was exported, when known.
	Date        string   `json:"date,omitempty"`
	Page        string   `json:"page"`
	Clicks      *float64 `json:"clicks,omitempty"`
	Impressions *float64 `json:"impressions,omitempty"`
	CTR         *float64 `json:"ctr,omitempty"`
	Position    *float64 `json:"position,omitempty"`
}

package eval

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/KLIXPERT-io/interlink/judge"
)

// Row is one backend combination's result on the test set.
type Row struct {
	// Backends names the models, as Backends writes it.
	Backends   string           `json:"backends"`
	Thresholds judge.Thresholds `json:"thresholds"`
	// Calibrated is true when Thresholds came from Calibrate and meet the
	// bars; false when they are the judge's own (or calibration found none).
	Calibrated bool    `json:"calibrated"`
	Metrics    Metrics `json:"metrics"`
}

// Report is the table `pay links eval` prints: one row per backend
// combination, all measured on the same test set.
type Report struct {
	// MinPrecision is the bar the calibrated rows had to clear.
	MinPrecision float64 `json:"min_precision"`
	Rows         []Row   `json:"rows"`
}

// Backends names a judge's models: "rerank X + decide Y", or "rules only"
// when it has none.
func Backends(j *judge.Judge) string {
	var parts []string
	if j != nil && j.Reranker != nil {
		parts = append(parts, "rerank "+j.Reranker.ID())
	}
	if j != nil && j.Decider != nil {
		parts = append(parts, "decide "+j.Decider.ID())
	}
	if len(parts) == 0 {
		return "rules only"
	}
	return strings.Join(parts, " + ")
}

// Evaluate makes a report row from a run: it calibrates on the results and
// measures the calibrated thresholds with the run's spend. When calibration
// finds no thresholds that meet the bars, the row keeps the judge's own
// thresholds, marked not calibrated.
func Evaluate(j *judge.Judge, results []Result, spend *Spend, minPrecision float64) Row {
	row := Row{Backends: Backends(j)}
	t, _, ok := Calibrate(results, minPrecision)
	if !ok {
		t = j.Thresholds()
	}
	row.Thresholds, row.Calibrated = t, ok
	row.Metrics = Measure(results, t, spend)
	return row
}

// Add appends a row.
func (r *Report) Add(row Row) { r.Rows = append(r.Rows, row) }

// WriteTable writes the report as an aligned text table. Unknown values
// (no precision because nothing was accepted, no time because nothing was
// timed) print as "–".
func (r Report) WriteTable(w io.Writer) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "BACKENDS\tHI\tLO\tDEC\tN\tPRECISION\tRECALL\tAUTO\tREVIEW\tLOST OK\tS/1000\tUSD/1000\tCALIBRATED")
	for _, row := range r.Rows {
		m, t := row.Metrics, row.Thresholds
		calibrated := "no"
		if row.Calibrated {
			calibrated = "yes"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%.2f\t%.2f\t%.2f\t%d\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n",
			row.Backends, t.Hi, t.Lo, t.Dec, m.N,
			share(m.Precision), share(m.Recall), share(m.AutoRecall), share(&m.ReviewShare),
			m.RejectedPositives, number(m.SecondsPer1000, "%.1f"), number(m.CostPer1000, "%.4f"), calibrated)
	}
	return tw.Flush() // tabwriter buffers; the write errors surface here
}

func share(v *float64) string {
	if v == nil {
		return "–"
	}
	return fmt.Sprintf("%.1f%%", *v*100)
}

func number(v *float64, format string) string {
	if v == nil {
		return "–"
	}
	return fmt.Sprintf(format, *v)
}

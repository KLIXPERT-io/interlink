package ledger

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Run is one line of the run log: what a command did and which data
// versions it used (plan §10, ILA §3 Orchestrator).
type Run struct {
	ID string `json:"id"`
	// Kind is the command: index, basics, optimize, apply, publish, revert,
	// verify or eval.
	Kind      string    `json:"kind"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	// Snapshot is the mapping snapshot the run used.
	Snapshot string `json:"snapshot,omitempty"`
	// SyncedAt is the CMS sync time of the index the run read.
	SyncedAt *time.Time `json:"synced_at,omitempty"`
	// Models maps a role (reranker, decider, drafter, embedder) to the
	// model id used.
	Models map[string]string `json:"models,omitempty"`
	// Counts are the run's numbers: pages read, candidates, proposals …
	Counts map[string]int `json:"counts,omitempty"`
	// Proposals are the ids the run created or changed.
	Proposals []string `json:"proposals,omitempty"`
	DryRun    bool     `json:"dry_run,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// RunID makes a run id from its kind and start time, sortable by time.
func RunID(kind string, at time.Time) string {
	return fmt.Sprintf("%s-%s", kind, at.UTC().Format("20060102T150405.000Z"))
}

// EncodeRun writes one run as a single JSON line.
func EncodeRun(w io.Writer, r Run) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// DecodeRuns reads a run log. A torn last line (the process died while
// appending) is skipped, not an error.
func DecodeRuns(r io.Reader) ([]Run, error) {
	var out []Run
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	var pending error
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		if pending != nil {
			return nil, pending
		}
		var run Run
		if err := json.Unmarshal(line, &run); err != nil {
			pending = fmt.Errorf("read run log: %w", err)
			continue
		}
		out = append(out, run)
	}
	return out, sc.Err()
}

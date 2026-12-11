package anthropic

import (
	"slices"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		name string
		text string
		n    int
		want []string
	}{
		{"plain array", `["Eins.", "Zwei."]`, 2, []string{"Eins.", "Zwei."}},
		{"fenced with preamble", "Gern:\n```json\n[\"Eins.\",\n \"Zwei.\"]\n```\nViel Erfolg.", 2, []string{"Eins.", "Zwei."}},
		{"bracket in the preamble", "Hier [3] Vorschläge: [\"Eins.\", \"Zwei.\", \"Drei.\"]", 3, []string{"Eins.", "Zwei.", "Drei."}},
		{"truncated array", `["Eins.", "Zwei.", "Dr`, 3, []string{"Eins.", "Zwei."}},
		{"unclosed fence", "```json\n[\"Eins.\", \"Zw", 3, []string{"Eins."}},
		{"non-strings skipped", `["Eins.", 2, {"x": 1}, "Zwei."]`, 3, []string{"Eins.", "Zwei."}},
		{"capped at n", `["Eins.", "Zwei.", "Drei."]`, 2, []string{"Eins.", "Zwei."}},
		{"repeats and blanks dropped", `[" Eins. ", "Eins.", "", "Zwei."]`, 3, []string{"Eins.", "Zwei."}},
		{"numbered list", "1. „Eins.“\n2) Zwei.\n3: \"Drei.\"", 3, []string{"Eins.", "Zwei.", "Drei."}},
		{"bullets", "- Eins.\n* Zwei.", 2, []string{"Eins.", "Zwei."}},
		{"single line", "  Ein einziger Satz.  ", 1, []string{"Ein einziger Satz."}},
		{"prose of several lines", "Hier.\nUnd hier.", 2, nil},
		{"empty array", "[]", 2, nil},
		{"empty", "", 1, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Parse(tc.text, tc.n); !slices.Equal(got, tc.want) {
				t.Errorf("Parse = %q, want %q", got, tc.want)
			}
		})
	}
}

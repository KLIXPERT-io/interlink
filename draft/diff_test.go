package draft

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDiff(t *testing.T) {
	tests := []struct {
		name               string
		original, proposed string
		ok                 bool
		at                 int
		text               string
	}{
		{
			name:     "sentence added at the end",
			original: "Sardinien hat viele Strände.",
			proposed: "Sardinien hat viele Strände. Ein Sardinien Urlaub lohnt sich im Juni.",
			ok:       true, at: len("Sardinien hat viele Strände."),
			text: " Ein Sardinien Urlaub lohnt sich im Juni.",
		},
		{
			name:     "sentence extended in the middle",
			original: "Am Strand von Cala Gonone ist es ruhig.",
			proposed: "Am Strand von Cala Gonone, ideal für einen Sardinien Urlaub, ist es ruhig.",
			ok:       true, at: len("Am Strand von Cala Gonone"),
			text: ", ideal für einen Sardinien Urlaub,",
		},
		{
			name:     "sentence added at the start",
			original: "Die Ostküste ist ruhig.",
			proposed: "Ein Sardinien Urlaub beginnt oft in Olbia. Die Ostküste ist ruhig.",
			ok:       true, at: 0,
			text: "Ein Sardinien Urlaub beginnt oft in Olbia. ",
		},
		{
			name:     "ambiguous: prefers the text that starts with a space",
			original: "Der Strand ist schön.",
			proposed: "Der feine, weiße Strand ist schön.",
			ok:       true, at: len("Der"),
			text: " feine, weiße",
		},
		{
			name:     "ambiguous: prefers the latest word boundary",
			original: "Ein Tag am Meer.",
			proposed: "Ein Tag am Meer und am Meer.",
			ok:       true, at: len("Ein Tag am Meer"),
			text: " und am Meer",
		},
		{
			name:     "ambiguous at a full stop: the new sentence goes after it",
			original: "Sardinien ist schön.",
			proposed: "Sardinien ist schön. Ein Urlaub dort ist schön.",
			ok:       true, at: len("Sardinien ist schön."),
			text: " Ein Urlaub dort ist schön.",
		},
		{name: "a word changed", original: "Viele Familien buchen früh.", proposed: "Viele Familien buchen rechtzeitig."},
		{name: "a word changed and text added", original: "Viele Familien buchen früh.", proposed: "Viele Familien reservieren früh, etwa für den Sardinien Urlaub."},
		{name: "text removed", original: "Viele Familien buchen früh.", proposed: "Familien buchen früh."},
		{name: "unchanged", original: "Viele Familien buchen früh.", proposed: "Viele Familien buchen früh."},
		{name: "two separate insertions", original: "Im Juni ist es warm.", proposed: "Im Juni ist es sehr warm und sonnig, auch am Abend."},
		{name: "quotes normalised", original: "Das „Smaragdmeer“ lockt.", proposed: "Das \"Smaragdmeer\" lockt im Sardinien Urlaub."},
		{name: "empty original", original: "", proposed: "Ein Sardinien Urlaub.", ok: true, at: 0, text: "Ein Sardinien Urlaub."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ins, ok := Diff(tt.original, tt.proposed)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v (insert %+v)", ok, tt.ok, ins)
			}
			if !ok {
				return
			}
			if ins.At != tt.at || ins.Text != tt.text {
				t.Fatalf("got At=%d Text=%q, want At=%d Text=%q", ins.At, ins.Text, tt.at, tt.text)
			}
			if got := tt.original[:ins.At] + ins.Text + tt.original[ins.At:]; got != tt.proposed {
				t.Fatalf("applying the insert gives %q", got)
			}
		})
	}
}

// An insertion of a letter next to the same letter can sit on either side of
// it; Diff must never cut a multi-byte letter in half to get there.
func TestDiffKeepsRunesWhole(t *testing.T) {
	for _, c := range []struct{ original, proposed string }{
		{"aä", "aää"},
		{"Kärnten", "Käärnten"},
		{"Größe", "Grööße"},
	} {
		ins, ok := Diff(c.original, c.proposed)
		if !ok {
			t.Fatalf("%q → %q: no insertion found", c.original, c.proposed)
		}
		if !utf8.ValidString(ins.Text) || !utf8.ValidString(c.original[:ins.At]) {
			t.Fatalf("%q → %q: insertion %+v splits a letter", c.original, c.proposed, ins)
		}
		if c.original[:ins.At]+ins.Text+c.original[ins.At:] != c.proposed {
			t.Fatalf("%q → %q: insertion %+v does not reproduce the proposal", c.original, c.proposed, ins)
		}
	}
}

func TestDiffLongParagraph(t *testing.T) {
	original := strings.Repeat("Am Meer ist es schön. ", 200)
	proposed := original + "Ein Sardinien Urlaub lohnt sich."
	ins, ok := Diff(original, proposed)
	if !ok || ins.At != len(original) || ins.Text != "Ein Sardinien Urlaub lohnt sich." {
		t.Fatalf("got %+v, %v", ins, ok)
	}
}

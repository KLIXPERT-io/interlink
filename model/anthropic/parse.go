package anthropic

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Parse reads up to n candidates from a model's answer. It tries, in order:
//
//  1. a JSON array of strings, inside a code fence or not, after any
//     preamble. A truncated array yields the strings completed before the
//     cut; elements that are not strings are skipped.
//  2. a numbered or bulleted list ("1. …", "2) …", "- …"), one candidate
//     per item, surrounding quotes removed.
//  3. an answer of a single line, taken as one candidate.
//
// Candidates are trimmed; empty ones and repeats are dropped.
func Parse(text string, n int) []string {
	cands, _ := parse(text, n)
	return cands
}

// parse also reports whether the candidates came from JSON, where a cut-off
// last element is already dropped; a list item cut off by the token limit
// is not recognisable as such.
func parse(text string, n int) ([]string, bool) {
	n = max(n, 1)
	body := unfence(text)
	if c := fromJSON(body); len(c) > 0 {
		return distinct(c, n), true
	}
	if c := fromList(body); len(c) > 0 {
		return distinct(c, n), false
	}
	if t := strings.TrimSpace(body); t != "" && !strings.Contains(t, "\n") && t != "[]" {
		return distinct([]string{unquote(t)}, n), false
	}
	return nil, false
}

// unfence returns the inside of the first code fence, or the text itself
// when there is none. An unclosed fence (a cut-off answer) runs to the end.
func unfence(text string) string {
	start := strings.Index(text, "```")
	if start < 0 {
		return text
	}
	rest := text[start+3:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
		rest = rest[nl+1:] // drop the info string, "json"
	} else {
		rest = strings.TrimPrefix(rest, "json")
	}
	if end := strings.Index(rest, "```"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

// fromJSON decodes the first array in the text that holds at least one
// string, token by token, so a truncated array still gives up what was
// complete.
func fromJSON(text string) []string {
	for off := 0; off < len(text); {
		i := strings.IndexByte(text[off:], '[')
		if i < 0 {
			return nil
		}
		off += i
		if out := arrayStrings(text[off:]); len(out) > 0 {
			return out
		}
		off++
	}
	return nil
}

func arrayStrings(s string) []string {
	dec := json.NewDecoder(strings.NewReader(s))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return nil
	}
	var out []string
	for dec.More() {
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
		if str, ok := v.(string); ok {
			out = append(out, str)
		}
	}
	return out
}

var listItem = regexp.MustCompile(`^\s*(?:\d{1,2}[.):]|[-*•])\s+(.+?)\s*$`)

func fromList(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if m := listItem.FindStringSubmatch(line); m != nil {
			out = append(out, unquote(m[1]))
		}
	}
	return out
}

// unquote removes one pair of quotes around the whole candidate, the way a
// model quotes a sentence it proposes: "…", „…“, »…«, «…».
func unquote(s string) string {
	s = strings.TrimSpace(s)
	for _, q := range [][2]string{{`"`, `"`}, {"„", "“"}, {"“", "”"}, {"»", "«"}, {"«", "»"}, {"'", "'"}} {
		if len(s) >= len(q[0])+len(q[1]) && strings.HasPrefix(s, q[0]) && strings.HasSuffix(s, q[1]) {
			inner := s[len(q[0]) : len(s)-len(q[1])]
			if !strings.Contains(inner, q[0]) && !strings.Contains(inner, q[1]) {
				return strings.TrimSpace(inner)
			}
		}
	}
	return s
}

func distinct(in []string, n int) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) == n {
			break
		}
	}
	return out
}

package draft

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// answerItems reads the strings out of one model answer. It tries, in order:
// a JSON value (also inside a code fence, with prose around it, or with raw
// line breaks inside its strings), then plain text, split into one item per
// line when lines is set, else into numbered or bulleted items, else kept as
// one item.
func answerItems(text string, lines bool) []string {
	body := stripFences(text)
	if body == "" {
		return nil
	}
	if items, ok := jsonStrings(body); ok {
		return items
	}
	if lines {
		return splitLines(body)
	}
	return splitNumbered(body)
}

// stripFences returns the content of the first Markdown code fence, or the
// trimmed text when there is none.
func stripFences(s string) string {
	i := strings.Index(s, "```")
	if i < 0 {
		return strings.TrimSpace(s)
	}
	rest := s[i+3:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 && strings.TrimSpace(rest[:nl]) != "" && !strings.ContainsAny(rest[:nl], "[{\"") {
		rest = rest[nl+1:] // the info string: ```json
	} else {
		rest = strings.TrimLeft(rest, "abcdefghijklmnopqrstuvwxyz")
	}
	if j := strings.Index(rest, "```"); j >= 0 {
		rest = rest[:j]
	}
	return strings.TrimSpace(rest)
}

// jsonStrings decodes s, or the part of s from its first "[" to its last
// "]", and collects the strings in it. An answer that is JSON as a whole is
// read as JSON even when it holds no usable string ("[]"); a bracketed part
// of prose counts only when it yields strings, so "Die Preise [2026] gelten."
// stays a paragraph.
func jsonStrings(s string) ([]string, bool) {
	if v, ok := decodeJSON(s); ok {
		switch v.(type) {
		case []any, map[string]any, string:
			return collectStrings(v), true
		}
	}
	if i, j := strings.IndexByte(s, '['), strings.LastIndexByte(s, ']'); i >= 0 && j > i && (i > 0 || j < len(s)-1) {
		if v, ok := decodeJSON(s[i : j+1]); ok {
			if out := collectStrings(v); len(out) > 0 {
				return out, true
			}
		}
	}
	return nil, false
}

func decodeJSON(s string) (any, bool) {
	var v any
	if json.Unmarshal([]byte(s), &v) == nil || json.Unmarshal([]byte(escapeControls(s)), &v) == nil {
		return v, true
	}
	return nil, false
}

// escapeControls escapes raw line breaks and tabs inside JSON strings, which
// models write when a paragraph has an inline line break, and which JSON
// forbids.
func escapeControls(s string) string {
	var b strings.Builder
	inString, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
		case inString && r == '\\':
			escaped = true
		case r == '"':
			inString = !inString
		case inString && r == '\n':
			b.WriteString(`\n`)
			continue
		case inString && r == '\r':
			b.WriteString(`\r`)
			continue
		case inString && r == '\t':
			b.WriteString(`\t`)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// textFields are the object fields a model puts its text in when it answers
// with objects instead of plain strings, in order of preference.
var textFields = []string{"text", "paragraph", "candidate", "phrase", "content", "anchor"}

// collectStrings takes the strings out of a decoded JSON value: a string, an
// array of strings or of objects with a text field, or an object holding
// such an array (the first by key name, so the result does not depend on map
// order).
func collectStrings(v any) []string {
	switch x := v.(type) {
	case string:
		if s := strings.TrimSpace(x); s != "" {
			return []string{s}
		}
	case []any:
		var out []string
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				if s := textField(m); s != "" {
					out = append(out, s)
				}
				continue
			}
			out = append(out, collectStrings(e)...)
		}
		return out
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if arr, ok := x[k].([]any); ok {
				if out := collectStrings(arr); len(out) > 0 {
					return out
				}
			}
		}
		if s := textField(x); s != "" {
			return []string{s}
		}
	}
	return nil
}

func textField(m map[string]any) string {
	for _, f := range textFields {
		if s, ok := m[f].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// itemMarker matches the start of a numbered or bulleted item: "1.", "2)",
// "-", "*", "•", "Variante 2:".
var itemMarker = regexp.MustCompile(`^\s*(?:\d{1,2}[.):]|[-*•]|(?i:variante|variant|kandidat|candidate|option)\s*\d{1,2}\s*[.:)]?)\s+`)

// splitNumbered splits plain text into its numbered or bulleted items. Text
// with fewer than two markers is one item: a single paragraph, kept whole
// with its inline line breaks.
func splitNumbered(s string) []string {
	lines := strings.Split(s, "\n")
	markers := 0
	for _, l := range lines {
		if itemMarker.MatchString(l) {
			markers++
		}
	}
	if markers < 2 {
		return []string{unquote(s)}
	}
	var out []string
	var cur []string
	flush := func() {
		if item := unquote(strings.TrimSpace(strings.Join(cur, "\n"))); item != "" {
			out = append(out, item)
		}
		cur = nil
	}
	for _, l := range lines {
		if loc := itemMarker.FindStringIndex(l); loc != nil {
			flush()
			l = l[loc[1]:]
		}
		cur = append(cur, l)
	}
	flush()
	return out
}

// splitLines splits plain text into one item per line, without list
// markers. A single line holding a comma or semicolon list is split there.
func splitLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if loc := itemMarker.FindStringIndex(l); loc != nil {
			l = l[loc[1]:]
		}
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	if len(out) == 1 {
		out = strings.FieldsFunc(out[0], func(r rune) bool { return r == ',' || r == ';' })
	}
	return out
}

// unquote removes straight double quotes around a whole answer. Typographic
// quotes stay: a paragraph may itself open and close with a quotation.
func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' && !strings.Contains(s[1:len(s)-1], `"`) {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

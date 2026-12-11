package guard

import (
	"errors"
	"strings"

	"github.com/KLIXPERT-io/interlink/mapping"
)

// Pattern is a url_pattern of exclusions.csv or protected.csv: one exact
// canonical URL, or a URL prefix written with a trailing "*". The zero
// Pattern is empty and matches every page, which is what an empty
// url_pattern means in protected.csv.
type Pattern struct {
	// Raw is the pattern as the file wrote it.
	Raw string `json:"raw"`
	// URL is the canonical URL, or the canonical prefix without its "*".
	URL    string `json:"url,omitempty"`
	Prefix bool   `json:"prefix,omitempty"`
}

// ParsePattern reads a url_pattern. The URL part goes through
// mapping.CanonicalURL, so a pattern and the page URLs it is compared with
// are spelled the same way (lowercase host, no default port). An empty
// pattern is the zero Pattern.
func ParsePattern(raw string) (Pattern, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Pattern{}, nil
	}
	p := Pattern{Raw: raw}
	u := raw
	if strings.HasSuffix(u, "*") {
		p.Prefix = true
		u = strings.TrimSuffix(u, "*")
	}
	if strings.Contains(u, "*") {
		return Pattern{}, errors.New("a * may only stand at the end of the pattern")
	}
	canon, err := mapping.CanonicalURL(u)
	if err != nil {
		var uerr *mapping.URLError
		if errors.As(err, &uerr) {
			return Pattern{}, errors.New(uerr.Message)
		}
		return Pattern{}, err
	}
	p.URL = canon
	return p, nil
}

// Empty reports whether the pattern is empty, i.e. matches every page.
func (p Pattern) Empty() bool { return p.URL == "" }

// Match reports whether the canonical URL u is covered by the pattern. An
// empty pattern matches everything; an empty u matches only an empty
// pattern, because a page whose URL is unknown cannot be placed.
func (p Pattern) Match(u string) bool {
	switch {
	case p.Empty():
		return true
	case u == "":
		return false
	case p.Prefix:
		return strings.HasPrefix(u, p.URL)
	}
	return u == p.URL
}

// String is the pattern as written.
func (p Pattern) String() string { return p.Raw }

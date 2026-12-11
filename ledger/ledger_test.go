package ledger

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/KLIXPERT-io/interlink/content"
)

var t0 = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

func page(id, url, text string) *content.Page {
	p := &content.Page{
		Ref:    content.Ref{Collection: "pages", ID: id},
		URL:    url,
		Status: content.StatusPublished,
		Paragraphs: []content.Paragraph{{
			Field: "content", Node: "root.children.0", Kind: content.KindParagraph,
			Text: text, Hash: content.ParagraphHash(text),
		}},
	}
	p.Seal()
	return p
}

func TestIndexRoundTripIsStableAndSorted(t *testing.T) {
	x := NewIndex("demo")
	x.Snapshot = "km-1"
	x.SyncedAt = t0
	x.Since["pages"] = t0.Add(-time.Hour)
	x.Put(page("2", "https://www.example.com/b/", "Zweiter Text."))
	x.Put(page("1", "https://www.example.com/a/", "Erster Text."))

	var a bytes.Buffer
	if err := Encode(&a, x); err != nil {
		t.Fatal(err)
	}
	if i, j := strings.Index(a.String(), `"id": "1"`), strings.Index(a.String(), `"id": "2"`); i < 0 || j < 0 || i > j {
		t.Fatalf("pages not sorted by key:\n%s", a.String())
	}
	y, err := DecodeIndex(bytes.NewReader(a.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := Encode(&b, y); err != nil {
		t.Fatal(err)
	}
	if a.String() != b.String() {
		t.Fatalf("round trip changed the document:\n%s\n---\n%s", a.String(), b.String())
	}
	if got := y.Get(content.Ref{Collection: "pages", ID: "1"}); got == nil || got.URL != "https://www.example.com/a/" {
		t.Fatalf("Get after decode = %+v", got)
	}
}

func TestIndexPutReportsChanges(t *testing.T) {
	x := NewIndex("demo")
	if !x.Put(page("1", "https://www.example.com/a/", "Text.")) {
		t.Fatal("a new page must count as changed")
	}
	if x.Put(page("1", "https://www.example.com/a/", "Text.")) {
		t.Fatal("the same content must not count as changed")
	}
	if !x.Put(page("1", "https://www.example.com/a/", "Anderer Text.")) {
		t.Fatal("new text must count as changed")
	}
	if !x.Remove(content.Ref{Collection: "pages", ID: "1"}) || len(x.Pages) != 0 {
		t.Fatal("Remove did not remove")
	}
}

func TestIndexRejectsNewerFormat(t *testing.T) {
	_, err := DecodeIndex(strings.NewReader(`{"format": 99, "pages": []}`))
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("err = %v, want a format error", err)
	}
}

func TestByURLAndByDoc(t *testing.T) {
	x := NewIndex("demo")
	en := page("1", "https://www.example.com/en/a/", "Text.")
	en.Ref.Locale = "en"
	de := page("1", "https://www.example.com/a/", "Text.")
	de.Ref.Locale = "de"
	x.Put(en)
	x.Put(de)
	x.Put(page("3", "", "Kein Pfad."))
	if got := len(x.ByURL()); got != 2 {
		t.Fatalf("ByURL has %d pages, want 2 (the page without URL is left out)", got)
	}
	// "pages/1@de" sorts before "pages/1@en": the first by key wins.
	if got := x.ByDoc()["pages/1"]; got != "https://www.example.com/a/" {
		t.Fatalf("ByDoc[pages/1] = %q", got)
	}
}

func proposal(anchor string) *Proposal {
	text := "Ein Urlaub auf Sardinien lohnt sich."
	p := &Proposal{
		Mode: ModeBasics, Priority: 1, Snapshot: "km-1",
		Target:        Target{URL: "https://www.example.com/sardinien-urlaub/"},
		Source:        Source{Ref: content.Ref{Collection: "posts", ID: "9"}},
		Field:         "content",
		Node:          "root.children.0",
		ParagraphHash: content.ParagraphHash(text),
		Span:          content.Span{Start: 4, End: 24},
		Anchor:        anchor,
		Original:      text,
	}
	return p
}

func TestNewIDIsDeterministic(t *testing.T) {
	a, b := proposal("Urlaub auf Sardinien"), proposal("Urlaub auf Sardinien")
	if NewID(a) != NewID(b) {
		t.Fatal("same proposal, different ids")
	}
	b.Span.Start++
	if NewID(a) == NewID(b) {
		t.Fatal("different span, same id")
	}
	if !strings.HasPrefix(NewID(a), "lp-") || len(NewID(a)) != 13 {
		t.Fatalf("id %q has the wrong shape", NewID(a))
	}
}

func TestAddKeepsDecisions(t *testing.T) {
	b := NewBook()
	p, added := b.Add(proposal("Urlaub auf Sardinien"), t0)
	if !added || p.Status != Proposed || len(p.History) != 1 {
		t.Fatalf("first Add: added=%v status=%s history=%d", added, p.Status, len(p.History))
	}
	if _, err := b.Move(p.ID, Approved, "anna", "passt", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	again, added := b.Add(proposal("Urlaub auf Sardinien"), t0.Add(time.Hour))
	if added || again.Status != Approved || again.Reviewer != "anna" {
		t.Fatalf("re-adding reset the decision: added=%v status=%s reviewer=%q", added, again.Status, again.Reviewer)
	}
	if len(b.Proposals) != 1 {
		t.Fatalf("book has %d proposals, want 1", len(b.Proposals))
	}
}

func TestLifeCycle(t *testing.T) {
	cases := []struct {
		path []Status
		ok   bool
	}{
		{[]Status{Approved, Drafted, Published, Verified, Reverted}, true},
		{[]Status{Approved, Published}, true},
		{[]Status{Rejected, Approved}, true},
		{[]Status{Stale, Proposed, Approved}, true},
		{[]Status{Drafted}, false},
		{[]Status{Approved, Drafted, Reverted, Proposed}, false},
		{[]Status{Rejected, Drafted}, false},
	}
	for _, c := range cases {
		p := proposal("Urlaub auf Sardinien")
		p.ID = NewID(p)
		p.Status = Proposed
		var err error
		for i, s := range c.path {
			if err = p.Move(s, "t", "", t0.Add(time.Duration(i)*time.Minute)); err != nil {
				break
			}
		}
		if (err == nil) != c.ok {
			t.Errorf("%v: err = %v, want ok=%v", c.path, err, c.ok)
		}
		var me *MoveError
		if err != nil && !errors.As(err, &me) {
			t.Errorf("%v: error is %T, want *MoveError", c.path, err)
		}
	}
}

func TestRejectionsAreRememberedByTextAnchorAndTarget(t *testing.T) {
	b := NewBook()
	p, _ := b.Add(proposal("Urlaub auf Sardinien"), t0)
	if _, err := b.Move(p.ID, Rejected, "anna", "falscher Kontext", t0); err != nil {
		t.Fatal(err)
	}
	if !b.Rejected(p.ParagraphHash, "urlaub auf SARDINIEN", p.Target.URL) {
		t.Fatal("rejection not found under a differently cased anchor")
	}
	if b.Rejected(content.ParagraphHash("Neuer Text."), p.Anchor, p.Target.URL) {
		t.Fatal("an edited paragraph must get a fresh chance")
	}
	if _, err := b.Move(p.ID, Approved, "ben", "doch ok", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if b.Rejected(p.ParagraphHash, p.Anchor, p.Target.URL) {
		t.Fatal("approving after a rejection must forget the rejection")
	}
}

func TestBookRoundTripAndQueries(t *testing.T) {
	b := NewBook()
	p1, _ := b.Add(proposal("Urlaub auf Sardinien"), t0)
	p2, _ := b.Add(proposal("Sardinien"), t0)
	p2.Rank = 1
	p1.Rank = 2
	if _, err := b.Move(p1.ID, Approved, "anna", "", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Move(p1.ID, Drafted, "engine", "", t0); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := Encode(&buf, b); err != nil {
		t.Fatal(err)
	}
	c, err := DecodeBook(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.List(Filter{}); len(got) != 2 || got[0].ID != p2.ID {
		t.Fatalf("List order = %v, want rank 1 first", ids(got))
	}
	if got := c.List(Filter{Statuses: []Status{Drafted}}); len(got) != 1 || got[0].ID != p1.ID {
		t.Fatalf("status filter = %v", ids(got))
	}
	if got := c.Live(); len(got) != 1 || got[0].ID != p1.ID {
		t.Fatalf("Live = %v", ids(got))
	}
	if c.Owns(p1.Source.Ref, "urlaub auf sardinien", p1.Target.URL) == nil {
		t.Fatal("Owns must find the engine's drafted link")
	}
	if got := c.Pending(p2.Source.Ref, p2.Field, p2.Node); len(got) != 1 || got[0].ID != p2.ID {
		t.Fatalf("Pending = %v", ids(got))
	}
}

func ids(ps []*Proposal) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

func TestRunLogSkipsTornLastLine(t *testing.T) {
	var buf bytes.Buffer
	for i := range 2 {
		at := t0.Add(time.Duration(i) * time.Minute)
		if err := EncodeRun(&buf, Run{ID: RunID("basics", at), Kind: "basics", StartedAt: at, EndedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	buf.WriteString(`{"id":"basics-2026`)
	runs, err := DecodeRuns(&buf)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 || runs[0].ID != "basics-20261211T090000.000Z" {
		t.Fatalf("runs = %+v", runs)
	}
	if _, err := DecodeRuns(strings.NewReader("garbage\n{\"id\":\"x\"}\n")); err == nil {
		t.Fatal("a broken line in the middle must be an error")
	}
}

func TestARevertedLinkIsRememberedLikeARejection(t *testing.T) {
	b := NewBook()
	p, _ := b.Add(proposal("Urlaub auf Sardinien"), t0)
	for _, to := range []Status{Approved, Drafted, Published, Reverted} {
		if _, err := b.Move(p.ID, to, "anna", "", t0); err != nil {
			t.Fatal(err)
		}
	}
	if !b.Rejected(p.ParagraphHash, p.Anchor, p.Target.URL) {
		t.Fatal("a link the engine took back must not be proposed again for the same paragraph")
	}
}

func TestWritesRoundTrip(t *testing.T) {
	b := NewBook()
	ref := content.Ref{Collection: "pages", ID: "7", Locale: "de"}
	if _, ok := b.LastWrite(ref); ok {
		t.Fatal("an empty book has no writes")
	}
	b.Wrote(ref, Write{Version: "2026-12-11T09:00:00.000Z", Hash: "abc", At: t0})
	var buf bytes.Buffer
	if err := Encode(&buf, b); err != nil {
		t.Fatal(err)
	}
	c, err := DecodeBook(&buf)
	if err != nil {
		t.Fatal(err)
	}
	w, ok := c.LastWrite(ref)
	if !ok || w.Version != "2026-12-11T09:00:00.000Z" || w.Hash != "abc" {
		t.Fatalf("LastWrite = %+v, %v", w, ok)
	}
	if _, ok := c.LastWrite(content.Ref{Collection: "pages", ID: "7", Locale: "en"}); ok {
		t.Fatal("another locale is another page")
	}
}

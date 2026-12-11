package match

import (
	"fmt"
	"strings"
	"testing"
)

// benchIndex builds a mapping of the size the plan expects (about 1,000
// targets with four anchors each) from made-up place names, so the benchmark
// needs no client data.
func benchIndex(b *testing.B) (*Index, []string) {
	syl := []string{"ka", "ro", "mi", "sa", "len", "ta", "dor", "via", "bu", "ner", "tos", "li"}
	var phrases []Phrase
	var places []string
	for i := range 1000 {
		place := strings.ToUpper(syl[i%12][:1]) + syl[i%12][1:] + syl[(i/12)%12] + syl[(i/144)%12]
		places = append(places, place)
		url := fmt.Sprintf("https://www.example.com/%d/", i)
		phrases = append(phrases,
			Phrase{Text: place + " Urlaub", Target: url, Source: SourceMainKeyword},
			Phrase{Text: place + " Reisen", Target: url, Source: SourceKeyword},
			Phrase{Text: "Hotels in " + place, Target: url, Source: SourceKeyword},
			Phrase{Text: place + "-Rundreise", Target: url, Source: SourceLinkVariant},
		)
	}
	ix := New(de(b), phrases, Options{})
	var paras []string
	for i := range 100 {
		p := places[(i*37)%len(places)]
		q := places[(i*91)%len(places)]
		paras = append(paras, fmt.Sprintf(
			"Wer einen Urlaub auf %s plant, sollte die beste Reisezeit kennen. Im Frühling ist es mild, "+
				"und die Strände sind noch leer. Unser Tipp für Ihre %surlaubs-Planung: Buchen Sie früh, "+
				"vergleichen Sie Hotels in %s und denken Sie an eine %s-Rundreise mit dem Mietwagen. "+
				"Romantik pur bietet ein Abend am Hafen, wenn die Sonne über dem Meer untergeht.", p, p, q, q))
	}
	return ix, paras
}

func BenchmarkFind(b *testing.B) {
	ix, paras := benchIndex(b)
	if len(ix.Find(paras[0])) < 3 {
		b.Fatalf("benchmark text finds too little: %q", got(ix.Find(paras[0])))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		ix.Find(paras[i%len(paras)])
	}
}

func BenchmarkNew(b *testing.B) {
	ix, _ := benchIndex(b)
	phrases := make([]Phrase, 0, ix.Len())
	for _, e := range ix.entries {
		phrases = append(phrases, e.Phrase)
	}
	a := de(b)
	b.ReportAllocs()
	for b.Loop() {
		New(a, phrases, Options{})
	}
}

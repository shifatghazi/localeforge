package tm

import (
	"context"
	"math"
	"testing"
)

func TestHashEmbedderSimilarity(t *testing.T) {
	ctx := context.Background()
	vecs, _ := HashEmbedder{}.Embed(ctx, []string{
		"Charge limit set to %1%",
		"Charge limit: %1%",
		"Do not drive the vehicle",
	})
	for _, v := range vecs {
		var n float64
		for _, x := range v {
			n += float64(x * x)
		}
		if math.Abs(n-1) > 1e-4 {
			t.Fatalf("vector not normalized: |v|^2 = %f", n)
		}
	}
	near, far := Cosine(vecs[0], vecs[1]), Cosine(vecs[0], vecs[2])
	if near <= far || near < 0.6 {
		t.Fatalf("expected similar strings to score higher: near=%.2f far=%.2f", near, far)
	}
}

func TestMemoryIndexSearch(t *testing.T) {
	ctx := context.Background()
	e := HashEmbedder{}
	idx := &MemoryIndex{}
	add := func(locale, src, tgt string) {
		v, _ := e.Embed(ctx, []string{src})
		if err := idx.Add(ctx, Entry{Locale: locale, Source: src, Target: tgt, Vector: v[0]}); err != nil {
			t.Fatal(err)
		}
	}
	add("de-DE", "Charge limit set to %1%", "Ladelimit auf %1% gesetzt")
	add("de-DE", "Open Charge Port", "Ladeanschluss öffnen")
	add("fr-FR", "Charge limit set to %1%", "Limite de charge réglée sur %1%")
	add("de-DE", "Open Charge Port", "Ladeanschluss öffnen!") // update, not duplicate

	q, _ := e.Embed(ctx, []string{"Charge limit changed to %1%"})
	got, err := idx.Search(ctx, "de-DE", q[0], 5, 0.3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || got[0].Target != "Ladelimit auf %1% gesetzt" {
		t.Fatalf("unexpected top match: %+v", got)
	}
	for _, m := range got {
		if m.Target == "Limite de charge réglée sur %1%" {
			t.Fatal("search leaked another locale")
		}
	}
	all, _ := idx.Search(ctx, "de-DE", q[0], 5, -1)
	if len(all) != 2 {
		t.Fatalf("expected 2 de-DE entries after update, got %d", len(all))
	}
}

func TestVectorLiteral(t *testing.T) {
	if got := VectorLiteral([]float32{0.5, -1, 0}); got != "[0.5,-1,0]" {
		t.Fatalf("got %s", got)
	}
}

package store

import (
	"context"
	"testing"

	"github.com/shifatghazi/localeforge/internal/qa"
)

func TestMemoryStoreQueryRows(t *testing.T) {
	ctx := context.Background()
	s := NewMemoryStore()
	for _, src := range []string{"Defrost", "Charge Limit", "Open Charge Port", "Keep Climate On"} {
		if _, err := s.UpsertUnit(ctx, Unit{Project: "ui", Context: "Screen", Key: src, Source: src}); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.SaveTranslation(ctx, Translation{UnitID: 1, Locale: "de-DE", Text: "Entfrosten", Status: StatusApproved})
	_ = s.SaveTranslation(ctx, Translation{UnitID: 2, Locale: "de-DE", Text: "Ladelimit", Status: StatusSuggested,
		Issues: []qa.Issue{{Code: "too_long", Severity: qa.Error}}})

	page, _ := s.QueryRows(ctx, Query{Project: "ui", Locale: "de-DE", Status: StatusMissing})
	if page.Total != 4 || page.Filtered != 2 {
		t.Fatalf("missing filter: total %d filtered %d", page.Total, page.Filtered)
	}
	page, _ = s.QueryRows(ctx, Query{Project: "ui", Locale: "de-DE", Search: "charge"})
	if page.Filtered != 2 {
		t.Fatalf("search: filtered %d", page.Filtered)
	}
	page, _ = s.QueryRows(ctx, Query{Project: "ui", Locale: "de-DE", OrderBy: "source", Desc: true, Limit: 2, Offset: 1})
	if len(page.Rows) != 2 || page.Rows[0].Source != "Keep Climate On" || page.Rows[1].Source != "Defrost" {
		t.Fatalf("sort/page: %+v", page.Rows)
	}
	if _, err := s.GetUnit(ctx, "other", 1); err != ErrNotFound {
		t.Fatalf("project isolation broken: %v", err)
	}
	stats, _ := s.Stats(ctx, "ui", []string{"de-DE"})
	if st := stats[0]; st.Approved != 1 || st.Suggested != 1 || st.Missing != 2 || st.QAErrors != 1 {
		t.Fatalf("stats %+v", st)
	}
}

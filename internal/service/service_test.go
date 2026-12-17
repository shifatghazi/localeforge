package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/shifatghazi/localeforge/internal/formats"
	"github.com/shifatghazi/localeforge/internal/llm"
	"github.com/shifatghazi/localeforge/internal/qa"
	"github.com/shifatghazi/localeforge/internal/store"
	"github.com/shifatghazi/localeforge/internal/tm"
)

// scripted returns canned answers in order and records the requests.
type scripted struct {
	answers  []string
	requests []llm.Request
}

func (s *scripted) Name() string { return "scripted" }
func (s *scripted) Translate(_ context.Context, r llm.Request) (string, error) {
	s.requests = append(s.requests, r)
	if len(s.answers) == 0 {
		return "", errors.New("no more answers")
	}
	a := s.answers[0]
	s.answers = s.answers[1:]
	return a, nil
}

func newService(t *testing.T, tr llm.Translator) *Service {
	t.Helper()
	g, err := qa.LoadGlossary("../../samples/glossary.json")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{
		Store: store.NewMemoryStore(), Memory: &tm.MemoryIndex{}, Embedder: tm.HashEmbedder{},
		Translator: tr, Glossary: g, SourceLang: "en-US",
	}
}

func importSample(t *testing.T, s *Service) ImportResult {
	t.Helper()
	data, err := os.ReadFile("../../samples/vehicle_ui_de.ts")
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.Import(context.Background(), "ui", "vehicle_ui_de.ts", data, "")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func unitID(t *testing.T, s *Service, source string) int64 {
	t.Helper()
	units, _ := s.Store.ListUnits(context.Background(), "ui")
	for _, u := range units {
		if u.Source == source {
			return u.ID
		}
	}
	t.Fatalf("unit %q not found", source)
	return 0
}

func TestImport(t *testing.T) {
	s := newService(t, llm.PseudoTranslator{})
	res := importSample(t, s)
	if res.Units != 14 || res.Translations != 5 || res.Indexed != 5 || res.Locale != "de-DE" {
		t.Fatalf("unexpected import result %+v", res)
	}
	// Re-importing is idempotent.
	res2 := importSample(t, s)
	units, _ := s.Store.ListUnits(context.Background(), "ui")
	if res2.Units != 14 || len(units) != 14 {
		t.Fatalf("re-import duplicated units: %d", len(units))
	}
}

func TestImportDemotesBrokenApprovedStrings(t *testing.T) {
	s := newService(t, llm.PseudoTranslator{})
	data, _ := os.ReadFile("../../samples/bad/vehicle_ui_de_broken.ts")
	res, err := s.Import(context.Background(), "ui", "broken.ts", data, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Indexed != 0 {
		t.Fatalf("broken strings must not enter translation memory, indexed %d", res.Indexed)
	}
	page, _ := s.Store.QueryRows(context.Background(), store.Query{Project: "ui", Locale: "de-DE", Status: store.StatusApproved})
	if page.Filtered != 0 {
		t.Fatalf("broken strings were approved: %+v", page.Rows)
	}
}

func TestSuggestUsesMemoryAndGlossary(t *testing.T) {
	tr := &scripted{answers: []string{"Ladelimit erreicht"}}
	s := newService(t, tr)
	importSample(t, s)
	id, _ := s.Store.UpsertUnit(context.Background(), store.Unit{Project: "ui", Context: "ChargingScreen", Key: "Charge Limit reached", Source: "Charge Limit reached", MaxLen: 24})

	sug, err := s.Suggest(context.Background(), "ui", id, "de-DE")
	if err != nil {
		t.Fatal(err)
	}
	if sug.Translation.Text != "Ladelimit erreicht" || sug.Translation.Status != store.StatusSuggested || sug.Attempts != 1 {
		t.Fatalf("unexpected suggestion %+v", sug)
	}
	req := tr.requests[0]
	if len(req.Memory) == 0 || req.Memory[0].Source != "Charge Limit" {
		t.Fatalf("expected TM match for 'Charge Limit', got %+v", req.Memory)
	}
	if len(req.Glossary) == 0 || req.Glossary[0].Expected != "Ladelimit" {
		t.Fatalf("expected glossary hit, got %+v", req.Glossary)
	}
	if req.MaxLen != 24 {
		t.Fatalf("max len not passed to model: %d", req.MaxLen)
	}
}

func TestSuggestSelfCorrectsAfterQAFailure(t *testing.T) {
	tr := &scripted{answers: []string{
		"Voll in Stunden",          // drops %1 and %2
		"Voll in: %1 Std. %2 Min.", // fixed
	}}
	s := newService(t, tr)
	importSample(t, s)
	sug, err := s.Suggest(context.Background(), "ui", unitID(t, s, "Time to full: %1 h %2 min"), "de-DE")
	if err != nil {
		t.Fatal(err)
	}
	if sug.Attempts != 2 || qa.HasErrors(sug.Translation.Issues) {
		t.Fatalf("expected a clean second attempt, got %+v", sug)
	}
	retry := tr.requests[1]
	if retry.PreviousAttempt != "Voll in Stunden" || len(retry.Problems) == 0 {
		t.Fatalf("QA feedback not sent to the model: %+v", retry)
	}
	m := s.Metrics()
	if m.Corrected != 1 || m.FirstPassOK != 0 {
		t.Fatalf("metrics = %+v", m)
	}
}

func TestSuggestReusesExactMemoryMatch(t *testing.T) {
	tr := &scripted{}
	s := newService(t, tr)
	importSample(t, s)
	// Same English string on a different screen.
	id, _ := s.Store.UpsertUnit(context.Background(), store.Unit{Project: "ui", Context: "QuickControls", Key: "Defrost", Source: "Defrost", MaxLen: 12})
	sug, err := s.Suggest(context.Background(), "ui", id, "de-DE")
	if err != nil {
		t.Fatal(err)
	}
	if sug.Translation.Text != "Entfrosten" || sug.Translation.Origin != "tm" || len(tr.requests) != 0 {
		t.Fatalf("expected TM reuse without a model call, got %+v (calls %d)", sug.Translation, len(tr.requests))
	}
}

func TestReviewBlocksBrokenApproval(t *testing.T) {
	s := newService(t, llm.PseudoTranslator{})
	importSample(t, s)
	id := unitID(t, s, "Connect to Wi-Fi to download updates")
	_, err := s.Review(context.Background(), "ui", id, "de-DE", "Mit WLAN verbinden, um Updates zu laden", store.StatusApproved)
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("expected ErrBlocked, got %v", err)
	}
	tr, err := s.Review(context.Background(), "ui", id, "de-DE", "Mit Wi-Fi verbinden, um Updates zu laden", store.StatusApproved)
	if err != nil {
		t.Fatal(err)
	}
	if tr.Status != store.StatusApproved || tr.Origin != "human" {
		t.Fatalf("unexpected %+v", tr)
	}
}

func TestPretranslateExportAndReport(t *testing.T) {
	s := newService(t, llm.PseudoTranslator{})
	importSample(t, s)
	ctx := context.Background()

	res, err := s.Pretranslate(ctx, "ui", "de-DE", 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Attempted != 9 || res.Clean+res.NeedsWork != 9 || len(res.Errors) != 0 {
		t.Fatalf("unexpected pretranslate result %+v", res)
	}

	// Approve one suggestion; suggestions are not exported until approved.
	id := unitID(t, s, "Keep Climate On")
	if _, err := s.Review(ctx, "ui", id, "de-DE", "Klima anlassen", store.StatusApproved); err != nil {
		t.Fatal(err)
	}
	out, err := s.Export(ctx, "ui", "de-DE", "ts")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := formats.ParseTS(out)
	if err != nil {
		t.Fatal(err)
	}
	approved := 0
	for _, u := range doc.Units {
		if u.State == formats.StateApproved {
			approved++
		}
		if strings.HasPrefix(u.Target, "[") {
			t.Fatalf("unapproved pseudo suggestion leaked into export: %q", u.Target)
		}
	}
	if approved != 6 || len(doc.Units) != 14 {
		t.Fatalf("export: %d approved of %d", approved, len(doc.Units))
	}

	rep, err := s.Report(ctx, "ui")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Locales) != 1 {
		t.Fatalf("report locales: %+v", rep.Locales)
	}
	de := rep.Locales[0]
	if de.Total != 14 || de.Approved != 6 || de.Suggested != 8 || de.Missing != 0 || de.ReleaseReady {
		t.Fatalf("unexpected health %+v", de)
	}
	if rep.Automation.Suggestions != 9 {
		t.Fatalf("automation metrics %+v", rep.Automation)
	}
}

func TestSeedIsIdempotent(t *testing.T) {
	s := newService(t, llm.PseudoTranslator{})
	ctx := context.Background()
	seeded, err := s.Seed(ctx)
	if err != nil || !seeded {
		t.Fatalf("first seed: seeded=%v err=%v", seeded, err)
	}
	seeded, err = s.Seed(ctx)
	if err != nil || seeded {
		t.Fatalf("second seed should be a no-op: seeded=%v err=%v", seeded, err)
	}
	ui, _ := s.Store.ListUnits(ctx, "ui")
	rn, _ := s.Store.ListUnits(ctx, "release-notes")
	if len(ui) != 14 || len(rn) != 5 {
		t.Fatalf("seeded %d ui and %d release-notes units", len(ui), len(rn))
	}
}

func TestSandboxIsIsolatedFromTranslationMemory(t *testing.T) {
	ctx := context.Background()
	s := newService(t, llm.PseudoTranslator{})
	project, err := s.NewSandbox(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !IsSandboxProject(project) {
		t.Fatalf("%q should be a sandbox project", project)
	}
	units, _ := s.Store.ListUnits(ctx, project)
	if len(units) == 0 {
		t.Fatal("sandbox has no strings")
	}
	var id int64
	for _, u := range units {
		if u.Source == "Open Charge Port" {
			id = u.ID
		}
	}
	// An anonymous visitor approves a (valid but odd) translation.
	if _, err := s.Review(ctx, project, id, "de-DE", "Klappe auf", store.StatusApproved); err != nil {
		t.Fatal(err)
	}
	// Neither the sandbox's imported approvals nor the visitor's edit may
	// reach the shared translation memory.
	vec, _ := s.Embedder.Embed(ctx, []string{"Open Charge Port"})
	matches, err := s.Memory.Search(ctx, "de-DE", vec[0], 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("sandbox leaked into translation memory: %+v", matches)
	}
	// The length check still blocks approvals inside a sandbox.
	if _, err := s.Review(ctx, project, id, "de-DE", "Ladeanschlussklappe jetzt öffnen", store.StatusApproved); !errors.Is(err, ErrBlocked) {
		t.Fatalf("expected ErrBlocked in sandbox, got %v", err)
	}
}

func TestIsSandboxProject(t *testing.T) {
	for p, want := range map[string]bool{
		"sandbox-abc123xyz0": true, "ui": false, "release-notes": false,
		"sandbox-": false, "sandbox-ABC123XYZ0": false, "sandbox-abc123xyz0/../ui": false,
	} {
		if got := IsSandboxProject(p); got != want {
			t.Errorf("IsSandboxProject(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestSuggestEncodesEmptyListsAsArrays(t *testing.T) {
	s := newService(t, llm.PseudoTranslator{})
	importSample(t, s)
	// No approved translation is similar to this string, so there are no
	// memory matches; the API must still send [] (the UI reads .length).
	sug, err := s.Suggest(context.Background(), "ui", unitID(t, s, "Cabin Overheat Protection"), "de-DE")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(sug)
	if strings.Contains(string(b), `"memory":null`) || strings.Contains(string(b), `"glossary":null`) {
		t.Fatalf("empty lists encoded as null: %s", b)
	}
}

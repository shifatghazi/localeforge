// Package service is the localization pipeline: import → suggest (RAG + LLM
// with a QA self-correction loop) → review → export, plus health reporting.
package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/shifatghazi/localeforge/internal/formats"
	"github.com/shifatghazi/localeforge/internal/llm"
	"github.com/shifatghazi/localeforge/internal/qa"
	"github.com/shifatghazi/localeforge/internal/store"
	"github.com/shifatghazi/localeforge/internal/tm"
	"github.com/shifatghazi/localeforge/samples"
)

// Service wires the pipeline together.
type Service struct {
	Store      store.Store
	Memory     tm.Index
	Embedder   tm.Embedder
	Translator llm.Translator
	Glossary   qa.Glossary
	SourceLang string

	// MaxAttempts bounds the QA self-correction loop (default 2).
	MaxAttempts int
	// MinMemoryScore is the similarity floor for TM matches (default 0.55).
	MinMemoryScore float64

	stats Metrics
}

// Metrics tracks automation reliability across the process lifetime.
type Metrics struct {
	Suggestions   atomic.Int64 // suggest calls
	FirstPassOK   atomic.Int64 // passed QA on the first model answer
	Corrected     atomic.Int64 // passed after QA feedback
	FailedQA      atomic.Int64 // still failing after all attempts
	ModelErrors   atomic.Int64 // API/transport errors
	ExactTMReuses atomic.Int64 // exact TM hit reused without a model call
	totalLatency  atomic.Int64 // nanoseconds spent in the model
}

// MetricsSnapshot is the JSON form of Metrics.
type MetricsSnapshot struct {
	Suggestions      int64   `json:"suggestions"`
	FirstPassOK      int64   `json:"first_pass_ok"`
	Corrected        int64   `json:"corrected_after_feedback"`
	FailedQA         int64   `json:"failed_qa"`
	ModelErrors      int64   `json:"model_errors"`
	ExactTMReuses    int64   `json:"exact_tm_reuses"`
	FirstPassRate    float64 `json:"first_pass_rate"`
	AvgModelLatencyM float64 `json:"avg_model_ms_per_suggestion"`
}

func (s *Service) maxAttempts() int {
	if s.MaxAttempts > 0 {
		return s.MaxAttempts
	}
	return 2
}

func (s *Service) minScore() float64 {
	if s.MinMemoryScore > 0 {
		return s.MinMemoryScore
	}
	return 0.55
}

// ImportResult summarizes an import.
type ImportResult struct {
	Format       string `json:"format"`
	Locale       string `json:"locale"`
	Units        int    `json:"units"`
	Translations int    `json:"translations"`
	Indexed      int    `json:"indexed_in_memory"`
}

// Import loads a .ts or XLIFF file into a project. Existing translations in
// the file are stored with QA results; approved ones seed the translation
// memory. localeOverride wins over the file's target language.
func (s *Service) Import(ctx context.Context, project, filename string, data []byte, localeOverride string) (ImportResult, error) {
	doc, err := formats.Parse(filename, data)
	if err != nil {
		return ImportResult{}, err
	}
	locale := formats.NormalizeLocale(localeOverride)
	if locale == "" {
		locale = doc.TargetLang
	}
	res := ImportResult{Format: doc.Format, Locale: locale}
	for _, u := range doc.Units {
		id, err := s.Store.UpsertUnit(ctx, store.Unit{
			Project: project, Context: u.Context, Key: u.Key,
			Source: u.Source, Comment: u.Comment, MaxLen: u.MaxLen,
		})
		if err != nil {
			return res, err
		}
		res.Units++
		if u.Target == "" || locale == "" || locale == s.SourceLang {
			continue
		}
		status := store.StatusDraft
		if u.State == formats.StateApproved {
			status = store.StatusApproved
		}
		issues := s.check(u.Source, u.Target, locale, u.MaxLen)
		if status == store.StatusApproved && qa.HasErrors(issues) {
			status = store.StatusDraft // never trust a broken "finished" string
		}
		if err := s.Store.SaveTranslation(ctx, store.Translation{
			UnitID: id, Locale: locale, Text: u.Target, Status: status, Origin: "import", Issues: issues,
		}); err != nil {
			return res, err
		}
		res.Translations++
		if status == store.StatusApproved && !IsSandboxProject(project) {
			if err := s.remember(ctx, locale, u.Source, u.Target); err != nil {
				return res, err
			}
			res.Indexed++
		}
	}
	return res, nil
}

// Suggestion is the result of Suggest.
type Suggestion struct {
	Translation store.Translation `json:"translation"`
	Attempts    int               `json:"attempts"`
	Memory      []tm.Match        `json:"memory"`
	Glossary    []qa.Hit          `json:"glossary"`
}

// Suggest machine-translates one unit. It retrieves similar approved
// translations (RAG), prompts the model with glossary rules and the UI
// length budget, runs QA on the answer, and feeds QA failures back to the
// model for another attempt.
func (s *Service) Suggest(ctx context.Context, project string, unitID int64, locale string) (Suggestion, error) {
	locale = formats.NormalizeLocale(locale)
	if locale == "" {
		return Suggestion{}, errors.New("locale is required")
	}
	u, err := s.Store.GetUnit(ctx, project, unitID)
	if err != nil {
		return Suggestion{}, err
	}
	s.stats.Suggestions.Add(1)

	vecs, err := s.Embedder.Embed(ctx, []string{u.Source})
	if err != nil {
		return Suggestion{}, fmt.Errorf("embed: %w", err)
	}
	matches, err := s.Memory.Search(ctx, locale, vecs[0], 3, s.minScore())
	if err != nil {
		return Suggestion{}, err
	}
	out := Suggestion{Memory: matches, Glossary: s.Glossary.Hits(u.Source, locale)}
	// Encode "no matches" as [] rather than null, so API clients can always
	// treat these as lists.
	if out.Memory == nil {
		out.Memory = []tm.Match{}
	}
	if out.Glossary == nil {
		out.Glossary = []qa.Hit{}
	}

	// An exact match that was already approved is reused verbatim:
	// consistent wording across screens, and no model cost.
	for _, m := range matches {
		if m.Source == u.Source {
			if issues := s.check(u.Source, m.Target, locale, u.MaxLen); !qa.HasErrors(issues) {
				s.stats.ExactTMReuses.Add(1)
				t := store.Translation{UnitID: u.ID, Locale: locale, Text: m.Target,
					Status: store.StatusSuggested, Origin: "tm", Issues: issues}
				out.Translation = t
				return out, s.Store.SaveTranslation(ctx, t)
			}
		}
	}

	req := llm.Request{
		Source: u.Source, Context: u.Context, Comment: u.Comment, Locale: locale,
		MaxLen: u.MaxLen, Glossary: out.Glossary, Memory: matches,
		Placeholders: qa.Placeholders(u.Source),
	}
	var text string
	var issues []qa.Issue
	for attempt := 1; attempt <= s.maxAttempts(); attempt++ {
		out.Attempts = attempt
		start := time.Now()
		text, err = s.Translator.Translate(ctx, req)
		s.stats.totalLatency.Add(int64(time.Since(start)))
		if err != nil {
			s.stats.ModelErrors.Add(1)
			return out, fmt.Errorf("translate: %w", err)
		}
		issues = s.check(u.Source, text, locale, u.MaxLen)
		if !qa.HasErrors(issues) {
			if attempt == 1 {
				s.stats.FirstPassOK.Add(1)
			} else {
				s.stats.Corrected.Add(1)
			}
			break
		}
		req.PreviousAttempt, req.Problems = text, issues
	}
	if qa.HasErrors(issues) {
		s.stats.FailedQA.Add(1)
	}
	t := store.Translation{UnitID: u.ID, Locale: locale, Text: text,
		Status: store.StatusSuggested, Origin: s.Translator.Name(), Issues: issues}
	out.Translation = t
	return out, s.Store.SaveTranslation(ctx, t)
}

// ErrBlocked is returned when a reviewer tries to approve a string that
// fails a release-blocking QA check.
var ErrBlocked = errors.New("translation has release-blocking QA errors")

// Review saves a reviewer's edit and/or decision. Approving adds the string
// to translation memory so future suggestions reuse it.
func (s *Service) Review(ctx context.Context, project string, unitID int64, locale, text string, status store.Status) (store.Translation, error) {
	locale = formats.NormalizeLocale(locale)
	if !store.ValidStatus(status) {
		return store.Translation{}, fmt.Errorf("invalid status %q", status)
	}
	u, err := s.Store.GetUnit(ctx, project, unitID)
	if err != nil {
		return store.Translation{}, err
	}
	if text == "" { // status-only change keeps the current text
		cur, err := s.Store.GetTranslation(ctx, unitID, locale)
		if err != nil {
			return store.Translation{}, fmt.Errorf("no translation to review: %w", err)
		}
		text = cur.Text
	}
	issues := s.check(u.Source, text, locale, u.MaxLen)
	if status == store.StatusApproved && qa.HasErrors(issues) {
		return store.Translation{Text: text, Issues: issues}, ErrBlocked
	}
	t := store.Translation{UnitID: unitID, Locale: locale, Text: text, Status: status, Origin: "human", Issues: issues}
	if err := s.Store.SaveTranslation(ctx, t); err != nil {
		return t, err
	}
	// Sandbox edits come from anonymous demo visitors, so they never reach the
	// shared translation memory that other projects' suggestions draw on.
	if status == store.StatusApproved && !IsSandboxProject(project) {
		if err := s.remember(ctx, locale, u.Source, text); err != nil {
			return t, err
		}
	}
	return t, nil
}

// PretranslateResult summarizes a batch run.
type PretranslateResult struct {
	Attempted int      `json:"attempted"`
	Clean     int      `json:"clean"`
	NeedsWork int      `json:"needs_work"`
	Errors    []string `json:"errors,omitempty"`
}

// Pretranslate suggests translations for up to limit untranslated units.
func (s *Service) Pretranslate(ctx context.Context, project, locale string, limit int) (PretranslateResult, error) {
	var res PretranslateResult
	page, err := s.Store.QueryRows(ctx, store.Query{Project: project, Locale: formats.NormalizeLocale(locale),
		Status: store.StatusMissing, Limit: limit})
	if err != nil {
		return res, err
	}
	for _, r := range page.Rows {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		res.Attempted++
		sug, err := s.Suggest(ctx, project, r.ID, locale)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("unit %d: %v", r.ID, err))
			continue
		}
		if qa.HasErrors(sug.Translation.Issues) {
			res.NeedsWork++
		} else {
			res.Clean++
		}
	}
	return res, nil
}

// Export builds a localized file. Unapproved strings are left untranslated
// so the build falls back to the source language rather than shipping an
// unreviewed string to the fleet.
func (s *Service) Export(ctx context.Context, project, locale, format string) ([]byte, error) {
	locale = formats.NormalizeLocale(locale)
	units, err := s.Store.ListUnits(ctx, project)
	if err != nil {
		return nil, err
	}
	doc := &formats.Document{Format: format, SourceLang: s.SourceLang, TargetLang: locale}
	for _, u := range units {
		fu := formats.Unit{Context: u.Context, Key: u.Key, Source: u.Source, Comment: u.Comment, MaxLen: u.MaxLen, State: formats.StateNew}
		if t, err := s.Store.GetTranslation(ctx, u.ID, locale); err == nil && t.Status == store.StatusApproved {
			fu.Target, fu.State = t.Text, formats.StateApproved
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		doc.Units = append(doc.Units, fu)
	}
	return formats.Write(format, doc)
}

// Report is the integration-health view of a project.
type Report struct {
	Project     string          `json:"project"`
	GeneratedAt time.Time       `json:"generated_at"`
	Locales     []LocaleHealth  `json:"locales"`
	Automation  MetricsSnapshot `json:"automation"`
}

// LocaleHealth adds release readiness to raw counts.
type LocaleHealth struct {
	store.LocaleStats
	Coverage     float64 `json:"coverage"` // approved / total
	ReleaseReady bool    `json:"release_ready"`
}

// Report computes per-locale coverage and automation reliability.
func (s *Service) Report(ctx context.Context, project string) (Report, error) {
	locales, err := s.Store.Locales(ctx, project)
	if err != nil {
		return Report{}, err
	}
	stats, err := s.Store.Stats(ctx, project, locales)
	if err != nil {
		return Report{}, err
	}
	r := Report{Project: project, GeneratedAt: time.Now().UTC(), Automation: s.Metrics()}
	for _, st := range stats {
		h := LocaleHealth{LocaleStats: st}
		if st.Total > 0 {
			h.Coverage = float64(st.Approved) / float64(st.Total)
		}
		h.ReleaseReady = st.Total > 0 && st.Approved == st.Total && st.QAErrors == 0
		r.Locales = append(r.Locales, h)
	}
	return r, nil
}

// Metrics returns a snapshot of automation counters.
func (s *Service) Metrics() MetricsSnapshot {
	m := MetricsSnapshot{
		Suggestions:   s.stats.Suggestions.Load(),
		FirstPassOK:   s.stats.FirstPassOK.Load(),
		Corrected:     s.stats.Corrected.Load(),
		FailedQA:      s.stats.FailedQA.Load(),
		ModelErrors:   s.stats.ModelErrors.Load(),
		ExactTMReuses: s.stats.ExactTMReuses.Load(),
	}
	modelCalls := m.FirstPassOK + m.Corrected + m.FailedQA
	if modelCalls > 0 {
		m.FirstPassRate = float64(m.FirstPassOK) / float64(modelCalls)
		m.AvgModelLatencyM = float64(s.stats.totalLatency.Load()) / float64(modelCalls) / 1e6
	}
	return m
}

func (s *Service) check(source, target, locale string, maxLen int) []qa.Issue {
	return qa.Check(qa.Input{Source: source, Target: target, Locale: locale, MaxLen: maxLen, Glossary: s.Glossary})
}

func (s *Service) remember(ctx context.Context, locale, source, target string) error {
	vecs, err := s.Embedder.Embed(ctx, []string{source})
	if err != nil {
		return fmt.Errorf("embed: %w", err)
	}
	return s.Memory.Add(ctx, tm.Entry{Locale: locale, Source: source, Target: target, Vector: vecs[0]})
}

// ParseStatus accepts a status string from an API caller.
func ParseStatus(s string) store.Status { return store.Status(strings.ToLower(strings.TrimSpace(s))) }

// Seed loads the bundled sample files into the "ui" and "release-notes"
// projects if they are empty, so a fresh demo deployment has data to show.
// Imports are idempotent, so concurrent seeding from several instances is safe.
func (s *Service) Seed(ctx context.Context) (bool, error) {
	seeds := []struct {
		project, file string
		data          []byte
	}{
		{"ui", "vehicle_ui_de.ts", samples.VehicleUIDE},
		{"release-notes", "release_notes_fr.xlf", samples.ReleaseNotesFR},
	}
	seeded := false
	for _, sd := range seeds {
		units, err := s.Store.ListUnits(ctx, sd.project)
		if err != nil {
			return seeded, err
		}
		if len(units) > 0 {
			continue
		}
		if _, err := s.Import(ctx, sd.project, sd.file, sd.data, ""); err != nil {
			return seeded, fmt.Errorf("seed %s: %w", sd.project, err)
		}
		seeded = true
	}
	return seeded, nil
}

// sandboxRe matches the throwaway projects that public demo visitors edit.
var sandboxRe = regexp.MustCompile(`^sandbox-[a-z0-9]{10}$`)

// IsSandboxProject reports whether project is a public demo sandbox.
func IsSandboxProject(project string) bool { return sandboxRe.MatchString(project) }

// NewSandbox creates a private copy of the sample vehicle UI project for one
// demo visitor and returns its name. Sandbox edits never touch the shared
// translation memory (see Review and Import).
func (s *Service) NewSandbox(ctx context.Context) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	project := "sandbox-" + string(b)
	if _, err := s.Import(ctx, project, "vehicle_ui_de.ts", samples.VehicleUIDE, ""); err != nil {
		return "", fmt.Errorf("create sandbox: %w", err)
	}
	return project, nil
}

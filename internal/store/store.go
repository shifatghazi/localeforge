// Package store persists source strings and their translations.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/shifatghazi/localeforge/internal/qa"
)

var ErrNotFound = errors.New("not found")

// Status is the review state of a translation.
type Status string

const (
	StatusMissing   Status = "missing"   // no translation (only appears in queries)
	StatusSuggested Status = "suggested" // machine suggestion awaiting review
	StatusDraft     Status = "draft"     // human-edited, not approved
	StatusApproved  Status = "approved"  // ships in the next build
	StatusRejected  Status = "rejected"  // reviewer rejected; needs rework
)

// ValidStatus reports whether s can be stored on a translation.
func ValidStatus(s Status) bool {
	switch s {
	case StatusSuggested, StatusDraft, StatusApproved, StatusRejected:
		return true
	}
	return false
}

// Unit is a source string in a project.
type Unit struct {
	ID      int64  `json:"id"`
	Project string `json:"project"`
	Context string `json:"context"`
	Key     string `json:"key"`
	Source  string `json:"source"`
	Comment string `json:"comment"`
	MaxLen  int    `json:"max_len"`
}

// Translation is a unit's text in one locale.
type Translation struct {
	UnitID    int64      `json:"unit_id"`
	Locale    string     `json:"locale"`
	Text      string     `json:"text"`
	Status    Status     `json:"status"`
	Origin    string     `json:"origin"` // "import", "human", "tm", or the model name
	Issues    []qa.Issue `json:"issues"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// Row joins a unit with its translation for the review table.
type Row struct {
	Unit
	Translation *Translation `json:"translation"`
}

// Query filters and pages rows for the review table.
type Query struct {
	Project string
	Locale  string
	Status  Status // empty = any; StatusMissing = untranslated only
	Search  string // matches context, source or translation
	OrderBy string // "id", "context", "source", "status", "updated"
	Desc    bool
	Offset  int
	Limit   int // 0 = no limit
}

// Page is a page of rows plus DataTables-style counts.
type Page struct {
	Rows     []Row
	Total    int // rows in project, before filtering
	Filtered int // rows matching the filter
}

// LocaleStats summarizes progress for a locale.
type LocaleStats struct {
	Locale    string `json:"locale"`
	Total     int    `json:"total"`
	Approved  int    `json:"approved"`
	Suggested int    `json:"suggested"`
	Draft     int    `json:"draft"`
	Rejected  int    `json:"rejected"`
	Missing   int    `json:"missing"`
	QAErrors  int    `json:"qa_errors"`
}

// Store is implemented by MemoryStore (tests, local dev) and SQLStore (MySQL).
type Store interface {
	// UpsertUnit inserts or updates by (project, context, key) and returns the id.
	UpsertUnit(ctx context.Context, u Unit) (int64, error)
	GetUnit(ctx context.Context, project string, id int64) (Unit, error)
	ListUnits(ctx context.Context, project string) ([]Unit, error)
	SaveTranslation(ctx context.Context, t Translation) error
	GetTranslation(ctx context.Context, unitID int64, locale string) (Translation, error)
	QueryRows(ctx context.Context, q Query) (Page, error)
	Stats(ctx context.Context, project string, locales []string) ([]LocaleStats, error)
	Locales(ctx context.Context, project string) ([]string, error)
}

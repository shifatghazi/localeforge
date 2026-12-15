package store

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/shifatghazi/localeforge/internal/qa"
)

// MemoryStore keeps everything in process memory.
type MemoryStore struct {
	mu     sync.RWMutex
	nextID int64
	units  map[int64]Unit
	byKey  map[string]int64
	trans  map[int64]map[string]Translation
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		units: map[int64]Unit{},
		byKey: map[string]int64{},
		trans: map[int64]map[string]Translation{},
	}
}

func unitKey(u Unit) string { return u.Project + "\x1f" + u.Context + "\x1f" + u.Key }

func (m *MemoryStore) UpsertUnit(_ context.Context, u Unit) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id, ok := m.byKey[unitKey(u)]; ok {
		u.ID = id
		m.units[id] = u
		return id, nil
	}
	m.nextID++
	u.ID = m.nextID
	m.units[u.ID] = u
	m.byKey[unitKey(u)] = u.ID
	return u.ID, nil
}

func (m *MemoryStore) GetUnit(_ context.Context, project string, id int64) (Unit, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.units[id]
	if !ok || u.Project != project {
		return Unit{}, ErrNotFound
	}
	return u, nil
}

func (m *MemoryStore) ListUnits(_ context.Context, project string) ([]Unit, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Unit
	for _, u := range m.units {
		if u.Project == project {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *MemoryStore) SaveTranslation(_ context.Context, t Translation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.units[t.UnitID]; !ok {
		return ErrNotFound
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = time.Now().UTC()
	}
	if m.trans[t.UnitID] == nil {
		m.trans[t.UnitID] = map[string]Translation{}
	}
	m.trans[t.UnitID][t.Locale] = t
	return nil
}

func (m *MemoryStore) GetTranslation(_ context.Context, unitID int64, locale string) (Translation, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.trans[unitID][locale]
	if !ok {
		return Translation{}, ErrNotFound
	}
	return t, nil
}

func (m *MemoryStore) QueryRows(ctx context.Context, q Query) (Page, error) {
	units, _ := m.ListUnits(ctx, q.Project)
	m.mu.RLock()
	defer m.mu.RUnlock()
	page := Page{Total: len(units)}
	search := strings.ToLower(q.Search)
	var rows []Row
	for _, u := range units {
		r := Row{Unit: u}
		if t, ok := m.trans[u.ID][q.Locale]; ok {
			t := t
			r.Translation = &t
		}
		if q.Status != "" && rowStatus(r) != q.Status {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(u.Context+"\n"+u.Source+"\n"+text(r)), search) {
			continue
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		c := compareRows(rows[i], rows[j], q.OrderBy)
		if c == 0 {
			c = cmpInt(rows[i].ID, rows[j].ID)
		}
		if q.Desc {
			return c > 0
		}
		return c < 0
	})
	page.Filtered = len(rows)
	if q.Offset > len(rows) {
		q.Offset = len(rows)
	}
	rows = rows[q.Offset:]
	if q.Limit > 0 && len(rows) > q.Limit {
		rows = rows[:q.Limit]
	}
	page.Rows = rows
	return page, nil
}

func (m *MemoryStore) Stats(ctx context.Context, project string, locales []string) ([]LocaleStats, error) {
	units, _ := m.ListUnits(ctx, project)
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []LocaleStats
	for _, loc := range locales {
		s := LocaleStats{Locale: loc, Total: len(units)}
		for _, u := range units {
			t, ok := m.trans[u.ID][loc]
			if !ok {
				s.Missing++
				continue
			}
			countStatus(&s, t.Status)
			if qa.HasErrors(t.Issues) {
				s.QAErrors++
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func (m *MemoryStore) Locales(ctx context.Context, project string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := map[string]bool{}
	for id, byLoc := range m.trans {
		if m.units[id].Project != project {
			continue
		}
		for l := range byLoc {
			seen[l] = true
		}
	}
	var out []string
	for l := range seen {
		out = append(out, l)
	}
	sort.Strings(out)
	return out, nil
}

func countStatus(s *LocaleStats, st Status) {
	switch st {
	case StatusApproved:
		s.Approved++
	case StatusSuggested:
		s.Suggested++
	case StatusDraft:
		s.Draft++
	case StatusRejected:
		s.Rejected++
	}
}

func rowStatus(r Row) Status {
	if r.Translation == nil {
		return StatusMissing
	}
	return r.Translation.Status
}

func text(r Row) string {
	if r.Translation == nil {
		return ""
	}
	return r.Translation.Text
}

func updated(r Row) time.Time {
	if r.Translation == nil {
		return time.Time{}
	}
	return r.Translation.UpdatedAt
}

func compareRows(a, b Row, by string) int {
	switch by {
	case "context":
		return strings.Compare(a.Context, b.Context)
	case "source":
		return strings.Compare(a.Source, b.Source)
	case "status":
		return strings.Compare(string(rowStatus(a)), string(rowStatus(b)))
	case "updated":
		return updated(a).Compare(updated(b))
	}
	return cmpInt(a.ID, b.ID)
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

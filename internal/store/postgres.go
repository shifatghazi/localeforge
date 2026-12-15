package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/shifatghazi/localeforge/internal/qa"
)

// PGStore implements Store on PostgreSQL (schema: db/postgres/000_store.sql).
// It lets the whole app run on a single Postgres database, which is how the
// serverless deployment (Vercel + Neon) works. Open db with lib/pq.
type PGStore struct {
	DB *sql.DB
}

const unitColumns = `id, project, context, unit_key, source, COALESCE(comment, ''), max_len`

func (s *PGStore) UpsertUnit(ctx context.Context, u Unit) (int64, error) {
	var id int64
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO units (project, context, unit_key, key_hash, source, comment, max_len)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (project, key_hash) DO UPDATE
			SET source = EXCLUDED.source, comment = EXCLUDED.comment, max_len = EXCLUDED.max_len
		RETURNING id`,
		u.Project, u.Context, u.Key, keyHash(u.Context, u.Key), u.Source, u.Comment, u.MaxLen).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("upsert unit: %w", err)
	}
	return id, nil
}

func (s *PGStore) GetUnit(ctx context.Context, project string, id int64) (Unit, error) {
	var u Unit
	err := s.DB.QueryRowContext(ctx, `SELECT `+unitColumns+` FROM units WHERE project = $1 AND id = $2`, project, id).
		Scan(&u.ID, &u.Project, &u.Context, &u.Key, &u.Source, &u.Comment, &u.MaxLen)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *PGStore) ListUnits(ctx context.Context, project string) ([]Unit, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+unitColumns+` FROM units WHERE project = $1 ORDER BY id`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Unit
	for rows.Next() {
		var u Unit
		if err := rows.Scan(&u.ID, &u.Project, &u.Context, &u.Key, &u.Source, &u.Comment, &u.MaxLen); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *PGStore) SaveTranslation(ctx context.Context, t Translation) error {
	issues, err := json.Marshal(t.Issues)
	if err != nil {
		return err
	}
	errCount := 0
	for _, i := range t.Issues {
		if i.Severity == qa.Error {
			errCount++
		}
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = time.Now().UTC()
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO translations (unit_id, locale, text, status, origin, issues, qa_errors, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8)
		ON CONFLICT (unit_id, locale) DO UPDATE
			SET text = EXCLUDED.text, status = EXCLUDED.status, origin = EXCLUDED.origin,
			    issues = EXCLUDED.issues, qa_errors = EXCLUDED.qa_errors, updated_at = EXCLUDED.updated_at`,
		t.UnitID, t.Locale, t.Text, string(t.Status), t.Origin, string(issues), errCount, t.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save translation: %w", err)
	}
	return nil
}

func (s *PGStore) GetTranslation(ctx context.Context, unitID int64, locale string) (Translation, error) {
	var (
		t      Translation
		issues sql.NullString
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT unit_id, locale, text, status, origin, issues::text, updated_at
		FROM translations WHERE unit_id = $1 AND locale = $2`, unitID, locale).
		Scan(&t.UnitID, &t.Locale, &t.Text, &t.Status, &t.Origin, &issues, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	t.Issues, err = decodeIssues(issues)
	return t, err
}

// args builds positional parameters ($1, $2, ...) as values are added.
type args []any

func (a *args) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

func (s *PGStore) QueryRows(ctx context.Context, q Query) (Page, error) {
	var page Page
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM units WHERE project = $1`, q.Project).Scan(&page.Total); err != nil {
		return page, err
	}

	var a args
	from := ` FROM units u LEFT JOIN translations t ON t.unit_id = u.id AND t.locale = ` + a.add(q.Locale) +
		` WHERE u.project = ` + a.add(q.Project)
	switch {
	case q.Status == StatusMissing:
		from += ` AND t.unit_id IS NULL`
	case q.Status != "":
		from += ` AND t.status = ` + a.add(string(q.Status))
	}
	if q.Search != "" {
		p := a.add("%" + escapeLike(q.Search) + "%")
		from += ` AND (u.context ILIKE ` + p + ` OR u.source ILIKE ` + p + ` OR t.text ILIKE ` + p + `)`
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from, a...).Scan(&page.Filtered); err != nil {
		return page, err
	}

	col, ok := orderColumns[q.OrderBy]
	if !ok {
		col = "u.id"
	}
	dir := "ASC NULLS FIRST"
	if q.Desc {
		dir = "DESC NULLS LAST"
	}
	query := `SELECT u.id, u.project, u.context, u.unit_key, u.source, COALESCE(u.comment, ''), u.max_len,
		t.text, t.status, t.origin, t.issues::text, t.updated_at` + from +
		fmt.Sprintf(` ORDER BY %s %s, u.id`, col, dir)
	if q.Limit > 0 {
		query += ` LIMIT ` + a.add(q.Limit) + ` OFFSET ` + a.add(q.Offset)
	}
	rows, err := s.DB.QueryContext(ctx, query, a...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			r                         Row
			text, status, origin, iss sql.NullString
			updated                   sql.NullTime
		)
		if err := rows.Scan(&r.ID, &r.Project, &r.Context, &r.Key, &r.Source, &r.Comment, &r.MaxLen,
			&text, &status, &origin, &iss, &updated); err != nil {
			return page, err
		}
		if status.Valid {
			issues, err := decodeIssues(iss)
			if err != nil {
				return page, err
			}
			r.Translation = &Translation{
				UnitID: r.ID, Locale: q.Locale, Text: text.String, Status: Status(status.String),
				Origin: origin.String, Issues: issues, UpdatedAt: updated.Time,
			}
		}
		page.Rows = append(page.Rows, r)
	}
	return page, rows.Err()
}

func (s *PGStore) Stats(ctx context.Context, project string, locales []string) ([]LocaleStats, error) {
	var out []LocaleStats
	for _, loc := range locales {
		st := LocaleStats{Locale: loc}
		err := s.DB.QueryRowContext(ctx, `
			SELECT COUNT(*),
				COUNT(*) FILTER (WHERE t.status = 'approved'),
				COUNT(*) FILTER (WHERE t.status = 'suggested'),
				COUNT(*) FILTER (WHERE t.status = 'draft'),
				COUNT(*) FILTER (WHERE t.status = 'rejected'),
				COUNT(*) FILTER (WHERE t.unit_id IS NULL),
				COUNT(*) FILTER (WHERE t.qa_errors > 0)
			FROM units u
			LEFT JOIN translations t ON t.unit_id = u.id AND t.locale = $1
			WHERE u.project = $2`, loc, project).
			Scan(&st.Total, &st.Approved, &st.Suggested, &st.Draft, &st.Rejected, &st.Missing, &st.QAErrors)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (s *PGStore) Locales(ctx context.Context, project string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT t.locale FROM translations t
		JOIN units u ON u.id = t.unit_id
		WHERE u.project = $1 ORDER BY t.locale`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

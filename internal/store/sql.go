package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shifatghazi/localeforge/internal/qa"
)

// SQLStore implements Store on MySQL 8 (schema: db/mysql/001_schema.sql).
// Open the *sql.DB with the go-sql-driver/mysql driver and parseTime=true.
type SQLStore struct {
	DB *sql.DB
}

// keyHash keeps the unique index small: unit keys can be long source strings.
func keyHash(context, key string) string {
	h := sha256.Sum256([]byte(context + "\x1f" + key))
	return hex.EncodeToString(h[:])
}

func (s *SQLStore) UpsertUnit(ctx context.Context, u Unit) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO units (project, context, unit_key, key_hash, source, comment, max_len)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			source = VALUES(source), comment = VALUES(comment), max_len = VALUES(max_len),
			id = LAST_INSERT_ID(id)`,
		u.Project, u.Context, u.Key, keyHash(u.Context, u.Key), u.Source, u.Comment, u.MaxLen)
	if err != nil {
		return 0, fmt.Errorf("upsert unit: %w", err)
	}
	return res.LastInsertId()
}

func (s *SQLStore) GetUnit(ctx context.Context, project string, id int64) (Unit, error) {
	var u Unit
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, project, context, unit_key, source, COALESCE(comment, ''), max_len
		FROM units WHERE project = ? AND id = ?`, project, id).
		Scan(&u.ID, &u.Project, &u.Context, &u.Key, &u.Source, &u.Comment, &u.MaxLen)
	if errors.Is(err, sql.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

func (s *SQLStore) ListUnits(ctx context.Context, project string) ([]Unit, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, project, context, unit_key, source, COALESCE(comment, ''), max_len
		FROM units WHERE project = ? ORDER BY id`, project)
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

func (s *SQLStore) SaveTranslation(ctx context.Context, t Translation) error {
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
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			text = VALUES(text), status = VALUES(status), origin = VALUES(origin),
			issues = VALUES(issues), qa_errors = VALUES(qa_errors), updated_at = VALUES(updated_at)`,
		t.UnitID, t.Locale, t.Text, string(t.Status), t.Origin, string(issues), errCount, t.UpdatedAt)
	if err != nil {
		return fmt.Errorf("save translation: %w", err)
	}
	return nil
}

func (s *SQLStore) GetTranslation(ctx context.Context, unitID int64, locale string) (Translation, error) {
	var (
		t      Translation
		issues sql.NullString
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT unit_id, locale, text, status, origin, issues, updated_at
		FROM translations WHERE unit_id = ? AND locale = ?`, unitID, locale).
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

// orderColumns whitelists sortable columns; user input never reaches SQL text.
var orderColumns = map[string]string{
	"id":      "u.id",
	"context": "u.context",
	"source":  "u.source",
	"status":  "t.status",
	"updated": "t.updated_at",
}

func (s *SQLStore) QueryRows(ctx context.Context, q Query) (Page, error) {
	var page Page
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM units WHERE project = ?`, q.Project).Scan(&page.Total); err != nil {
		return page, err
	}

	from := ` FROM units u LEFT JOIN translations t ON t.unit_id = u.id AND t.locale = ? WHERE u.project = ?`
	args := []any{q.Locale, q.Project}
	switch {
	case q.Status == StatusMissing:
		from += ` AND t.unit_id IS NULL`
	case q.Status != "":
		from += ` AND t.status = ?`
		args = append(args, string(q.Status))
	}
	if q.Search != "" {
		like := "%" + escapeLike(q.Search) + "%"
		from += ` AND (u.context LIKE ? OR u.source LIKE ? OR t.text LIKE ?)`
		args = append(args, like, like, like)
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*)`+from, args...).Scan(&page.Filtered); err != nil {
		return page, err
	}

	col, ok := orderColumns[q.OrderBy]
	if !ok {
		col = "u.id"
	}
	dir := "ASC"
	if q.Desc {
		dir = "DESC"
	}
	query := `SELECT u.id, u.project, u.context, u.unit_key, u.source, COALESCE(u.comment, ''), u.max_len,
		t.text, t.status, t.origin, t.issues, t.updated_at` + from +
		fmt.Sprintf(` ORDER BY %s %s, u.id %s`, col, dir, dir)
	if q.Limit > 0 {
		query += ` LIMIT ? OFFSET ?`
		args = append(args, q.Limit, q.Offset)
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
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

func (s *SQLStore) Stats(ctx context.Context, project string, locales []string) ([]LocaleStats, error) {
	var out []LocaleStats
	for _, loc := range locales {
		st := LocaleStats{Locale: loc}
		err := s.DB.QueryRowContext(ctx, `
			SELECT COUNT(*),
				COALESCE(SUM(t.status = 'approved'), 0),
				COALESCE(SUM(t.status = 'suggested'), 0),
				COALESCE(SUM(t.status = 'draft'), 0),
				COALESCE(SUM(t.status = 'rejected'), 0),
				COALESCE(SUM(t.unit_id IS NULL), 0),
				COALESCE(SUM(t.qa_errors > 0), 0)
			FROM units u
			LEFT JOIN translations t ON t.unit_id = u.id AND t.locale = ?
			WHERE u.project = ?`, loc, project).
			Scan(&st.Total, &st.Approved, &st.Suggested, &st.Draft, &st.Rejected, &st.Missing, &st.QAErrors)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (s *SQLStore) Locales(ctx context.Context, project string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT t.locale FROM translations t
		JOIN units u ON u.id = t.unit_id
		WHERE u.project = ? ORDER BY t.locale`, project)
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

func decodeIssues(s sql.NullString) ([]qa.Issue, error) {
	if !s.Valid || s.String == "" || s.String == "null" {
		return nil, nil
	}
	var issues []qa.Issue
	if err := json.Unmarshal([]byte(s.String), &issues); err != nil {
		return nil, fmt.Errorf("decode issues: %w", err)
	}
	return issues, nil
}

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

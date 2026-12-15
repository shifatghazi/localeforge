package tm

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
)

// PGVectorIndex stores the translation memory in PostgreSQL with the
// pgvector extension and searches it with cosine distance (<=>), backed by
// an HNSW index. db must be opened with a Postgres driver (lib/pq).
type PGVectorIndex struct {
	DB *sql.DB
}

func (p *PGVectorIndex) Add(ctx context.Context, e Entry) error {
	_, err := p.DB.ExecContext(ctx, `
		INSERT INTO tm_entries (locale, source, target, embedding)
		VALUES ($1, $2, $3, $4::vector)
		ON CONFLICT (locale, source)
		DO UPDATE SET target = EXCLUDED.target, embedding = EXCLUDED.embedding, updated_at = now()`,
		e.Locale, e.Source, e.Target, VectorLiteral(e.Vector))
	return err
}

func (p *PGVectorIndex) Search(ctx context.Context, locale string, q []float32, k int, minScore float64) ([]Match, error) {
	rows, err := p.DB.QueryContext(ctx, `
		SELECT source, target, 1 - (embedding <=> $2::vector) AS score
		FROM tm_entries
		WHERE locale = $1
		ORDER BY embedding <=> $2::vector
		LIMIT $3`,
		locale, VectorLiteral(q), k)
	if err != nil {
		return nil, fmt.Errorf("tm search: %w", err)
	}
	defer rows.Close()
	var out []Match
	for rows.Next() {
		var m Match
		if err := rows.Scan(&m.Source, &m.Target, &m.Score); err != nil {
			return nil, err
		}
		if m.Score >= minScore {
			out = append(out, m)
		}
	}
	return out, rows.Err()
}

// VectorLiteral formats a vector the way pgvector parses it: "[0.1,0.2,...]".
func VectorLiteral(v []float32) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'f', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}

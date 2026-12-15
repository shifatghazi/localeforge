// Package db embeds the SQL schemas so the app can migrate itself on
// platforms without init scripts (e.g. Vercel + Neon). Docker Compose mounts
// the same files as database init scripts.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
)

//go:embed mysql/*.sql postgres/*.sql
var files embed.FS

// MigratePostgres applies every postgres/*.sql file in name order. The files
// only use CREATE ... IF NOT EXISTS, so running this on each start is safe.
func MigratePostgres(ctx context.Context, conn *sql.DB) error {
	names, err := fs.Glob(files, "postgres/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		stmt, err := files.ReadFile(name)
		if err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, string(stmt)); err != nil {
			return fmt.Errorf("migrate %s: %w", name, err)
		}
	}
	return nil
}

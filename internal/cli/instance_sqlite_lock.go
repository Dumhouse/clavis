package cli

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"

	"github.com/dumhouse/clavis/internal/store"
)

// Use a separate SQLite lock file so the guard stays held across an atomic
// replacement of the actual database. SQLite releases the lock on process exit.
func lockInstanceSQLite(ctx context.Context, path string, exclusive bool) (func(), error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := store.SQLiteFileURL(absolute + ".clavis-lock")
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	release := func() {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		_ = conn.Close()
		_ = db.Close()
	}
	statement := "BEGIN"
	if exclusive {
		statement = "BEGIN EXCLUSIVE"
	}
	if _, err := conn.ExecContext(ctx, statement); err != nil {
		release()
		return nil, fmt.Errorf("cannot lock SQLite instance; stop Clavis before restoring or starting another process: %w", err)
	}
	if !exclusive {
		var count int
		if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&count); err != nil {
			release()
			return nil, fmt.Errorf("cannot start SQLite instance while a restore is running: %w", err)
		}
	}
	return release, nil
}

// Package backup creates and restores encrypted, consistent database backups.
package backup

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Magic prefixes every encrypted backup file.
const Magic = "CLVBK1\n"

const (
	filePrefix = "clavis-"
	fileSuffix = ".clvbk"
)

// FileName returns the backup name for a timestamp. The layout sorts
// lexicographically, which Prune relies on.
func FileName(at time.Time) string {
	return filePrefix + at.UTC().Format("20060102T150405Z") + fileSuffix
}

func backupCipher(key []byte) (cipher.AEAD, error) {
	sum := sha256.Sum256(append(append([]byte(nil), key...), []byte("clavis-backup-v1")...))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypt seals plaintext with a root key. The same root key is required to
// restore, so it must be stored separately from the backup.
func Encrypt(key, plaintext []byte) ([]byte, error) {
	gcm, err := backupCipher(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(append([]byte(Magic), nonce...), nonce, plaintext, []byte(Magic)), nil
}

// Decrypt opens a backup file produced by Encrypt.
func Decrypt(key, data []byte) ([]byte, error) {
	if !strings.HasPrefix(string(data), Magic) {
		return nil, fmt.Errorf("not a Clavis backup")
	}
	gcm, err := backupCipher(key)
	if err != nil {
		return nil, err
	}
	payload := data[len(Magic):]
	if len(payload) < gcm.NonceSize() {
		return nil, fmt.Errorf("truncated backup")
	}
	return gcm.Open(nil, payload[:gcm.NonceSize()], payload[gcm.NonceSize():], []byte(Magic))
}

// SnapshotSQLite writes a consistent database copy with VACUUM INTO. An empty
// file at dest is replaced.
func SnapshotSQLite(ctx context.Context, db *sql.DB, dest string) error {
	if err := os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("sqlite backup: remove %s: %w", dest, err)
	}
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", dest); err != nil {
		return fmt.Errorf("sqlite backup: %w", err)
	}
	return nil
}

// SnapshotPostgres dumps a Postgres database with pg_dump.
func SnapshotPostgres(ctx context.Context, dsn, dest string) error {
	command := exec.CommandContext(ctx, "pg_dump", "--dbname", dsn, "--file", dest, "--no-owner", "--no-privileges")
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		return fmt.Errorf("pg_dump: %w (is pg_dump installed?)", err)
	}
	return nil
}

// RestorePostgres loads a dump with psql.
func RestorePostgres(ctx context.Context, dsn, path string) error {
	// Check the target inside the same transaction used by the restore.
	const emptyTarget = `DO $$ BEGIN
		IF EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname <> 'information_schema' AND left(n.nspname, 3) <> 'pg_')
		THEN RAISE EXCEPTION 'restore target must be an empty database'; END IF;
	END $$`
	command := exec.CommandContext(ctx, "psql", "--no-psqlrc", "--set", "ON_ERROR_STOP=1",
		"--single-transaction", "--dbname", dsn, "--command", emptyTarget, "--file", path)
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		return fmt.Errorf("psql restore failed: %w (check that psql is installed and the destination is empty)", err)
	}
	return nil
}

// Prune keeps the newest keep backups in dir and returns the names removed.
func Prune(dir string, keep int) ([]string, error) {
	if keep < 1 {
		keep = 1
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, filePrefix) || !strings.HasSuffix(name, fileSuffix) {
			continue
		}
		files = append(files, name)
	}
	sort.Strings(files)
	if len(files) <= keep {
		return nil, nil
	}
	removed := make([]string, 0, len(files)-keep)
	for _, name := range files[:len(files)-keep] {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return removed, err
		}
		removed = append(removed, name)
	}
	return removed, nil
}

// Summary describes what a verified backup contains. It holds counts only.
type Summary struct {
	Format        string `json:"format"`
	Orgs          int    `json:"orgs"`
	Projects      int    `json:"projects"`
	Environments  int    `json:"environments"`
	Secrets       int    `json:"secrets"`
	IntegrityNote string `json:"integrity,omitempty"`
}

// VerifySQLite checks a restored SQLite copy: SQLite's own integrity check,
// then counts of the main tables, so an empty or truncated backup is caught.
func VerifySQLite(ctx context.Context, db *sql.DB) (Summary, error) {
	summary := Summary{Format: "sqlite"}
	var check string
	if err := db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&check); err != nil {
		return summary, fmt.Errorf("integrity check: %w", err)
	}
	if check != "ok" {
		return summary, fmt.Errorf("the database copy is damaged: %s", check)
	}
	summary.IntegrityNote = "ok"
	for _, table := range []struct {
		name string
		dest *int
	}{
		{"orgs", &summary.Orgs}, {"projects", &summary.Projects},
		{"environments", &summary.Environments}, {"items", &summary.Secrets},
	} {
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table.name).Scan(table.dest); err != nil { //nolint:gosec // G202: fixed table names
			return summary, fmt.Errorf("read %s: %w", table.name, err)
		}
	}
	if summary.Orgs == 0 {
		return summary, fmt.Errorf("the backup contains no organizations; it is empty or from a server that was never set up")
	}
	return summary, nil
}

// VerifyPostgresDump checks that a decrypted pg_dump file looks complete. A
// full restore test needs a spare Postgres server; this catches truncation.
func VerifyPostgresDump(plaintext []byte) (Summary, error) {
	text := string(plaintext)
	if !strings.Contains(text, "PostgreSQL database dump") {
		return Summary{}, fmt.Errorf("this does not look like a PostgreSQL dump")
	}
	if !strings.Contains(text, "CREATE TABLE") {
		return Summary{}, fmt.Errorf("the dump has no tables")
	}
	if !strings.Contains(text, "PostgreSQL database dump complete") {
		return Summary{}, fmt.Errorf("the dump is cut short (no completion marker)")
	}
	return Summary{Format: "postgres"}, nil
}

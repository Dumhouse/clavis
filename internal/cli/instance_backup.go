package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dumhouse/clavis/internal/backup"
	"github.com/dumhouse/clavis/internal/config"
	"github.com/dumhouse/clavis/internal/store"
)

func createInstanceBackup(ctx context.Context, cfg *config.Config) ([]byte, error) {
	root, err := loadRootKey(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer root.Zero()
	dir, err := os.MkdirTemp("", "clavis-instance-backup-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "snapshot")
	if cfg.Database.Driver == "postgres" {
		st, err := store.OpenPostgres(ctx, cfg.Database.DSN)
		if err != nil {
			return nil, err
		}
		defer func() { _ = st.Close() }()
		if err := verifyRootKey(ctx, st, root); err != nil {
			return nil, err
		}
		if err := backup.SnapshotPostgres(ctx, cfg.Database.DSN, path); err != nil {
			return nil, err
		}
	} else {
		if _, err := os.Stat(cfg.Database.Path); err != nil {
			return nil, err
		}
		st, err := store.Open(ctx, cfg.Database.Path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = st.Close() }()
		if err := verifyRootKey(ctx, st, root); err != nil {
			return nil, err
		}
		if err := backup.SnapshotSQLite(ctx, st.DB(), path); err != nil {
			return nil, err
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return backup.Encrypt(root[:], raw)
}

func openInstanceBackup(ctx context.Context, cfg *config.Config, encrypted []byte) ([]byte, backup.Summary, error) {
	var summary backup.Summary
	root, err := loadRootKey(ctx, cfg)
	if err != nil {
		return nil, summary, err
	}
	defer root.Zero()
	raw, err := backup.Decrypt(root[:], encrypted)
	if err != nil {
		return nil, summary, fmt.Errorf("could not decrypt the backup with this server's root key: %w", err)
	}
	if cfg.Database.Driver == "postgres" {
		summary, err = backup.VerifyPostgresDump(raw)
	} else {
		summary, err = verifySQLiteBackup(ctx, raw)
	}
	if err != nil {
		clear(raw)
		return nil, summary, err
	}
	return raw, summary, nil
}

func inspectInstanceBackup(ctx context.Context, cfg *config.Config, encrypted []byte) (backup.Summary, error) {
	raw, summary, err := openInstanceBackup(ctx, cfg, encrypted)
	clear(raw)
	return summary, err
}

func restoreInstanceBackup(ctx context.Context, cfg *config.Config, encrypted []byte) (string, error) {
	raw, _, err := openInstanceBackup(ctx, cfg, encrypted)
	if err != nil {
		return "", err
	}
	defer clear(raw)
	if cfg.Database.Driver == "postgres" {
		dir, err := os.MkdirTemp("", "clavis-instance-restore-*")
		if err != nil {
			return "", err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path := filepath.Join(dir, "restore.sql")
		if err := writeNewPrivateFile(path, raw); err != nil {
			return "", err
		}
		return "", backup.RestorePostgres(ctx, cfg.Database.DSN, path)
	}

	db := cfg.Database.Path
	unlock, err := lockInstanceSQLite(ctx, db, true)
	if err != nil {
		return "", err
	}
	defer unlock()
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(db + suffix); !os.IsNotExist(err) {
			return "", fmt.Errorf("SQLite sidecar %q exists or cannot be checked; stop Clavis cleanly before restoring", suffix)
		}
	}
	dir, err := os.MkdirTemp(filepath.Dir(db), ".clavis-restore-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	staged := filepath.Join(dir, "database")
	if err := writeNewPrivateFile(staged, raw); err != nil {
		return "", err
	}
	previous := ""
	if _, err := os.Lstat(db); err == nil {
		previous = db + ".bak-" + filepath.Base(dir)
		if err := os.Link(db, previous); err != nil {
			return "", fmt.Errorf("retain the previous SQLite database: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.Rename(staged, db); err != nil {
		if previous != "" {
			_ = os.Remove(previous)
		}
		return "", fmt.Errorf("install verified SQLite database: %w", err)
	}
	return previous, nil
}

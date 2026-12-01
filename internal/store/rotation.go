package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dumhouse/clavis/internal/audit"
)

// OrgKeyRotation is one org's re-wrapped key material.
type OrgKeyRotation struct {
	OrgID      string
	Wrapped    []byte
	KeyVersion int
}

// UserMFARotation is one user's re-encrypted MFA secret.
type UserMFARotation struct {
	UserID     string
	Ciphertext []byte
	Enabled    bool
}

// ListAllOrgs returns every org. Used by instance-wide maintenance.
func (s *Store) ListAllOrgs(ctx context.Context) ([]Org, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+orgColumns+` FROM orgs ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("store: list all orgs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Org
	for rows.Next() {
		var org Org
		var createdAt, updatedAt string
		if err := rows.Scan(&org.ID, &org.Slug, &org.Name, &org.Settings, &org.WrappedOrgKey,
			&org.KeyVersion, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("store: scan org: %w", err)
		}
		var err error
		if org.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, err
		}
		if org.UpdatedAt, err = parseTime(updatedAt); err != nil {
			return nil, err
		}
		out = append(out, org)
	}
	return out, rows.Err()
}

// ListUsersWithMFA returns users who have an encrypted TOTP secret.
func (s *Store) ListUsersWithMFA(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userColumns+` FROM users
		WHERE mfa_secret_ciphertext IS NOT NULL AND length(mfa_secret_ciphertext) > 0
		ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("store: list users with MFA: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *user)
	}
	return out, rows.Err()
}

// ApplyRootKeyRotation commits all re-wrapped org keys and re-encrypted MFA
// secrets atomically.
func (s *Store) ApplyRootKeyRotation(ctx context.Context, orgs []OrgKeyRotation, users []UserMFARotation, checkpoints []audit.Checkpoint) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin root key rotation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := formatTime(time.Now().UTC())
	for _, org := range orgs {
		if _, err := tx.ExecContext(ctx, `UPDATE orgs SET wrapped_org_key = ?, key_version = ?, updated_at = ?
			WHERE id = ?`, org.Wrapped, org.KeyVersion, now, org.OrgID); err != nil {
			return fmt.Errorf("store: rotate org key %s: %w", org.OrgID, err)
		}
	}
	for _, user := range users {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET mfa_secret_ciphertext = ?, updated_at = ?
			WHERE id = ?`, user.Ciphertext, now, user.UserID); err != nil {
			return fmt.Errorf("store: rotate MFA secret %s: %w", user.UserID, err)
		}
	}
	for _, cp := range checkpoints {
		res, err := tx.ExecContext(ctx, `UPDATE audit_checkpoints SET signature = ?, public_key = ? WHERE id = ?`, cp.Signature, cp.PublicKey, cp.ID)
		if err != nil {
			return fmt.Errorf("store: rotate audit checkpoint key: %w", err)
		}
		if err := expectOne(res, "rotate audit checkpoint key"); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit root key rotation: %w", err)
	}
	return nil
}

// OldestOrgKey returns the oldest org's id and wrapped key, so a starting
// server can check that its root key belongs to this database. ok is false when
// there are no orgs yet.
func (s *Store) OldestOrgKey(ctx context.Context) (orgID string, wrapped []byte, ok bool, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT id, wrapped_org_key FROM orgs ORDER BY created_at LIMIT 1`).Scan(&orgID, &wrapped)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("store: oldest org key: %w", err)
	}
	return orgID, wrapped, true, nil
}

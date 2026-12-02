package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dumhouse/clavis/internal/backup"
	"github.com/dumhouse/clavis/internal/config"
	"github.com/dumhouse/clavis/internal/crypto"
	"github.com/dumhouse/clavis/internal/store"
)

func TestBackupEncryptionRoundTripAndTamper(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	plaintext := []byte("database bytes with wrapped keys")
	encrypted, err := backup.Encrypt(key, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := backup.Decrypt(key, encrypted)
	if err != nil || !bytes.Equal(decrypted, plaintext) {
		t.Fatalf("decrypt = %q %v", decrypted, err)
	}
	encrypted[len(encrypted)-1] ^= 0xff
	if _, err := backup.Decrypt(key, encrypted); err == nil {
		t.Fatal("tampered backup decrypted")
	}
}

func TestVerifySQLiteBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	snapshot := func() []byte {
		t.Helper()
		dest := filepath.Join(dir, "snap.db")
		if err := backup.SnapshotSQLite(ctx, st.DB(), dest); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}

	// A backup of a server that was never set up is flagged as empty.
	if _, err := verifySQLiteBackup(ctx, snapshot()); err == nil || !strings.Contains(err.Error(), "no organizations") {
		t.Fatalf("empty backup: %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB().ExecContext(ctx,
		"INSERT INTO orgs (id, slug, name, wrapped_org_key, created_at, updated_at) VALUES ('o1','acme','Acme',x'00',?,?)", now, now); err != nil {
		t.Fatal(err)
	}
	summary, err := verifySQLiteBackup(ctx, snapshot())
	if err != nil || summary.Orgs != 1 || summary.IntegrityNote != "ok" {
		t.Fatalf("good backup: %+v %v", summary, err)
	}

	// Bytes that are not a database are rejected.
	if _, err := verifySQLiteBackup(ctx, []byte("this is not a database file at all, just text")); err == nil {
		t.Fatal("garbage accepted")
	}
}

func TestVerifyPostgresDump(t *testing.T) {
	good := []byte("--\n-- PostgreSQL database dump\n--\nCREATE TABLE a ();\n-- PostgreSQL database dump complete\n")
	if _, err := backup.VerifyPostgresDump(good); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.VerifyPostgresDump(good[:len(good)-30]); err == nil {
		t.Fatal("truncated dump accepted")
	}
}

func TestRestoreWithWrongRootKeyLeavesDatabaseUntouched(t *testing.T) {
	st, dir := guardStore(t)
	ctx := context.Background()
	right, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	addOrgUnder(t, st, right)
	t.Setenv("CLAVIS_DATA_DIR", dir)
	t.Setenv("CLAVIS_ROOT_KEY", "")
	keyPath := filepath.Join(dir, "root.key")
	if err := crypto.NewFileProvider(keyPath, false).Save(ctx, right); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "backup.enc")
	create := newAdminBackupCommand(&Options{})
	create.SetArgs([]string{"--out", path})
	if err := create.ExecuteContext(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "clavis.db")
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := crypto.NewFileProvider(keyPath, false).Save(ctx, wrong); err != nil {
		t.Fatal(err)
	}
	restore := newAdminRestoreCommand(&Options{})
	restore.SetArgs([]string{path, "--yes"})
	if err := restore.ExecuteContext(ctx); err == nil {
		t.Fatal("wrong root key restored the backup")
	}
	after, err := os.ReadFile(dbPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("restore modified database: %v", err)
	}
}

func TestLocalInstanceBackupUIAndSQLiteRestore(t *testing.T) {
	st, dir := guardStore(t)
	ctx := context.Background()
	root, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Database.Path = filepath.Join(dir, "clavis.db")
	cfg.Keys.RootKeyFile = filepath.Join(dir, "root.key")
	if err := crypto.NewFileProvider(cfg.Keys.RootKeyFile, false).Save(ctx, root); err != nil {
		t.Fatal(err)
	}
	addOrgUnder(t, st, root)
	const host = "127.0.0.1:8081"
	const path = "/test-private-path/"
	ui := instanceBackupUI(cfg, host, path, true)
	form := url.Values{"operation": {"backup"}}.Encode()
	post := func(body io.Reader, contentType, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://"+host+path, body)
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Origin", origin)
		rec := httptest.NewRecorder()
		ui.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(strings.NewReader(form), "application/x-www-form-urlencoded", "https://example.test"); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-origin backup = %d", rec.Code)
	}
	resp := post(strings.NewReader(form), "application/x-www-form-urlencoded", "http://"+host)
	if resp.Code != http.StatusOK || !bytes.HasPrefix(resp.Body.Bytes(), []byte(backup.Magic)) {
		t.Fatalf("download: %d", resp.Code)
	}
	submit := func(action string) *httptest.ResponseRecorder {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		if err := writer.WriteField("operation", action); err != nil {
			t.Fatal(err)
		}
		if err := writer.WriteField("confirmation", "RESTORE"); err != nil {
			t.Fatal(err)
		}
		file, err := writer.CreateFormFile("archive", "backup.clvbk")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(resp.Body.Bytes()); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		return post(&body, writer.FormDataContentType(), "http://"+host)
	}
	if verify := submit("verify"); verify.Code != http.StatusOK || !strings.Contains(verify.Body.String(), "Backup verified") {
		t.Fatalf("verify: %d %s", verify.Code, verify.Body)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	unlock, err := lockInstanceSQLite(ctx, cfg.Database.Path, false)
	if err != nil {
		t.Fatal(err)
	}
	locked := submit("restore")
	unlock()
	if locked.Code != http.StatusBadRequest || !strings.Contains(locked.Body.String(), "cannot lock SQLite") {
		t.Fatalf("restore while server lock is held: %d %s", locked.Code, locked.Body)
	}
	if restored := submit("restore"); restored.Code != http.StatusOK || !strings.Contains(restored.Body.String(), "Database restored") {
		t.Fatalf("restore: %d %s", restored.Code, restored.Body)
	}
	previous, err := filepath.Glob(cfg.Database.Path + ".bak-*")
	if err != nil || len(previous) != 1 {
		t.Fatalf("previous database: %v, %v", previous, err)
	}
	current, err := store.Open(ctx, cfg.Database.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = current.Close() }()
	if err := verifyRootKey(ctx, current, root); err != nil {
		t.Fatal(err)
	}
}

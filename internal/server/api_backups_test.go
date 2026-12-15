package server_test

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dumhouse/clavis/internal/backup"
)

func TestPortableBackupAccessAndRestore(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)
	const envRoute = "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets"
	const backupPath = "/api/v1/backups/portable"
	const restorePath = "/api/v1/backups/restore"
	const archivedValue = "portable-test-before"
	key := strings.Repeat("12", 32)
	expiresAt := time.Now().UTC().Truncate(time.Second).Add(time.Hour)
	write := func(method, path, value string) {
		t.Helper()
		body := map[string]string{"value": value}
		if method == http.MethodPost {
			body["key"] = "PORTABLE_KEY"
			body["expires_at"] = expiresAt.Format(time.RFC3339)
		}
		rec := owner.request(method, path, body)
		if rec.Code >= 300 {
			t.Fatalf("write: %d %s", rec.Code, rec.Body)
		}
	}
	write(http.MethodPost, envRoute, archivedValue)
	if rec := owner.request(http.MethodPost, "/api/v1/orgs/acme/projects", map[string]string{"slug": "other", "name": "Other"}); rec.Code != http.StatusCreated {
		t.Fatalf("create second project: %d %s", rec.Code, rec.Body)
	}
	scope := map[string]string{"org": "acme", "project": "web-app", "recovery_key": key}
	if rec := owner.request(http.MethodPost, backupPath, scope); rec.Code != http.StatusForbidden {
		t.Fatalf("portable backup over remote HTTP = %d", rec.Code)
	}
	created := owner.request(http.MethodPost, "https://example.test"+backupPath, scope)
	if created.Code != http.StatusOK || strings.Contains(created.Body.String(), archivedValue) {
		t.Fatalf("backup: %d %s", created.Code, created.Body)
	}
	result := decode[struct{ Archive []byte }](t, created)
	if !bytes.HasPrefix(result.Archive, []byte(backup.PortableMagic)) || bytes.Contains(result.Archive, []byte(archivedValue)) {
		t.Fatal("backup did not contain ciphertext")
	}
	contents, err := backup.OpenPortable(key, result.Archive)
	if err != nil || len(contents) != 1 || contents[0].Project != "web-app" {
		t.Fatalf("archive did not honor project scope: %v", err)
	}
	all := owner.request(http.MethodPost, "https://example.test"+backupPath, map[string]string{"recovery_key": key})
	if all.Code != http.StatusOK {
		t.Fatalf("all backups = %d %s", all.Code, all.Body)
	}
	allArchive := decode[struct{ Archive []byte }](t, all)
	contents, err = backup.OpenPortable(key, allArchive.Archive)
	if err != nil || len(contents) != 2 {
		t.Fatalf("archive did not contain both projects: %v, count %d", err, len(contents))
	}

	invite := owner.request(http.MethodPost, "/api/v1/orgs/acme/invites", map[string]string{"role": "Viewer"})
	inv := decode[struct{ URL string }](t, invite)
	link, err := url.Parse(inv.URL)
	if err != nil {
		t.Fatal(err)
	}
	viewer := &apiClient{t: t, h: f.srv.Handler()}
	joined := viewer.request(http.MethodPost, "/api/v1/invites/"+link.Query().Get("token")+"/accept", map[string]string{
		"name": "Backup Viewer", "email": "backup-viewer@example.test", "password": "portable viewer password",
	})
	if joined.Code != http.StatusOK {
		t.Fatalf("join: %d %s", joined.Code, joined.Body)
	}
	if rec := viewer.request(http.MethodPost, "https://example.test"+backupPath, scope); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer backup: %d %s", rec.Code, rec.Body)
	}
	if rec := viewer.request(http.MethodPost, "https://example.test"+restorePath, map[string]any{
		"archive": result.Archive, "recovery_key": key, "confirm": true,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer restore: %d %s", rec.Code, rec.Body)
	}
	write(http.MethodPut, envRoute+"/PORTABLE_KEY", "portable-test-after")
	checkValue := func(expected string) {
		t.Helper()
		rec := owner.request(http.MethodGet, envRoute+"/PORTABLE_KEY?reveal=true", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), expected) {
			t.Fatalf("value: %d %s; expected %q", rec.Code, rec.Body, expected)
		}
	}
	restore := func(recovery string, confirm bool) int {
		t.Helper()
		rec := owner.request(http.MethodPost, "https://example.test"+restorePath, map[string]any{
			"archive": result.Archive, "recovery_key": recovery, "confirm": confirm,
		})
		if rec.Code == http.StatusOK {
			response := decode[struct {
				Failed   bool `json:"failed"`
				Projects []struct {
					Count   int  `json:"count"`
					Applied bool `json:"applied"`
				} `json:"projects"`
			}](t, rec)
			if response.Failed || len(response.Projects) != 1 || response.Projects[0].Count != 1 || response.Projects[0].Applied != confirm {
				t.Fatalf("unexpected restore result: %s", rec.Body)
			}
		}
		return rec.Code
	}
	if got := restore(strings.Repeat("34", 32), true); got != http.StatusUnprocessableEntity {
		t.Fatalf("wrong recovery key: %d", got)
	}
	if got := restore(key, false); got != http.StatusOK {
		t.Fatalf("preview = %d", got)
	}
	tampered := bytes.Clone(result.Archive)
	tampered[len(tampered)-1] ^= 1
	invalid := owner.request(http.MethodPost, "https://example.test"+restorePath, map[string]any{
		"archive": tampered, "recovery_key": key, "confirm": true,
	})
	if invalid.Code != http.StatusUnprocessableEntity {
		t.Fatalf("tampered archive: %d", invalid.Code)
	}

	checkValue("portable-test-after")
	if got := restore(key, true); got != http.StatusOK {
		t.Fatalf("restore = %d", got)
	}
	checkValue(archivedValue)
	restored := owner.request(http.MethodGet, envRoute+"/PORTABLE_KEY?reveal=true", nil)
	body := decode[struct {
		ExpiresAt time.Time `json:"expires_at"`
	}](t, restored)
	if !body.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("restored expiry = %s; expected %s", body.ExpiresAt, expiresAt)
	}
}

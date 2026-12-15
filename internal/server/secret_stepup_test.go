package server_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newMachineToken mints a machine identity on the Developer role scoped to
// web-app/dev and returns its token.
func newMachineToken(t *testing.T, owner *apiClient, name string) string {
	t.Helper()
	created := owner.request(http.MethodPost, "/api/v1/orgs/acme/identities", map[string]any{
		"name": name, "type": "machine", "role": "Developer",
		"project": "web-app", "environment": "dev",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create identity = %d body=%s", created.Code, created.Body)
	}
	return decode[struct {
		Token string `json:"token"`
	}](t, created).Token
}

// TestSecretDeleteRequiresStepUp covers F13: deleting a secret joins the
// sensitive-action class (mint/rotate/revoke identity), so a human session
// must present a fresh step-up token. Machine tokens stay exempt: they are
// scoped, expiring and audited.
func TestSecretDeleteRequiresStepUp(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)
	machineToken := newMachineToken(t, owner, "deleter-ci")

	env := "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets/step-up-key"
	if rec := owner.request(http.MethodPost, "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets",
		map[string]any{"key": "step-up-key", "value": "v1", "kind": "variable"}); rec.Code != http.StatusCreated {
		t.Fatalf("create secret = %d body=%s", rec.Code, rec.Body)
	}

	// Human session without step-up: 403 reauth_required.
	rec := owner.request(http.MethodDelete, env, nil)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "reauth_required") {
		t.Fatalf("delete without reauth = %d body=%s", rec.Code, rec.Body)
	}

	// Human session with a fresh step-up token: 204.
	ok := owner.requestHeaders(http.MethodDelete, env, nil,
		map[string]string{"X-Clavis-Reauth": owner.reauth("correct horse battery staple")})
	if ok.Code != http.StatusNoContent {
		t.Fatalf("delete with reauth = %d body=%s", ok.Code, ok.Body)
	}

	// Recreate under a fresh key; a scoped machine token deletes without any
	// step-up header.
	machineEnv := "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets/step-up-key-mt"
	if rec := owner.request(http.MethodPost, "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets",
		map[string]any{"key": "step-up-key-mt", "value": "v2", "kind": "variable"}); rec.Code != http.StatusCreated {
		t.Fatalf("re-create secret = %d body=%s", rec.Code, rec.Body)
	}
	req := httptest.NewRequest(http.MethodDelete, machineEnv, nil)
	req.Header.Set("Authorization", "Bearer "+machineToken)
	mrec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(mrec, req)
	if mrec.Code != http.StatusNoContent {
		t.Fatalf("machine delete = %d body=%s", mrec.Code, mrec.Body)
	}
}

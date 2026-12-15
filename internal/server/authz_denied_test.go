package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dumhouse/clavis/internal/audit"
)

// newDeveloperToken creates a machine identity on the Developer role scoped to
// web-app/dev and returns its id and token.
func newDeveloperToken(t *testing.T, owner *apiClient, name string) (string, string) {
	t.Helper()
	created := owner.request(http.MethodPost, "/api/v1/orgs/acme/identities", map[string]any{
		"name": name, "type": "machine", "role": "Developer",
		"project": "web-app", "environment": "dev",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create identity = %d body=%s", created.Code, created.Body)
	}
	out := decode[struct {
		Identity struct {
			ID string `json:"id"`
		} `json:"identity"`
		Token string `json:"token"`
	}](t, created)
	if !strings.HasPrefix(out.Token, "clv_mt_") {
		t.Fatalf("token = %q", out.Token)
	}
	return out.Identity.ID, out.Token
}

func auditEvents(t *testing.T, f *fixture, orgID string) []audit.Event {
	t.Helper()
	events, err := f.st.ListAuditEvents(context.Background(), orgID, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// TestAuthorizationDenialsAudited covers issue #102: every RBAC denial (403)
// must land in the verifiable audit chain as authz.denied, like
// agent.command_denied already does.
func TestAuthorizationDenialsAudited(t *testing.T) {
	f := newFixture(t)
	owner, setup := f.setup(t)
	orgID := setup.Orgs[0].ID
	identityID, token := newDeveloperToken(t, owner, "limited-ci")

	// Denial 1: role management is outside the Developer (secrets-axis) role.
	roleReq := httptest.NewRequest(http.MethodPost, "/api/v1/orgs/acme/roles",
		strings.NewReader(`{"name":"Escalator","permissions":["*"]}`))
	roleReq.Header.Set("Authorization", "Bearer "+token)
	roleReq.Header.Set("Content-Type", "application/json")
	roleRec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(roleRec, roleReq)
	if roleRec.Code != http.StatusForbidden {
		t.Fatalf("roles.create = %d body=%s", roleRec.Code, roleRec.Body)
	}

	// Denial 2: production is outside the token's environment scope.
	prodReq := httptest.NewRequest(http.MethodGet, "/api/v1/orgs/acme/projects/web-app/environments/prod/secrets", nil)
	prodReq.Header.Set("Authorization", "Bearer "+token)
	prodRec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(prodRec, prodReq)
	if prodRec.Code != http.StatusForbidden {
		t.Fatalf("prod secrets = %d body=%s", prodRec.Code, prodRec.Body)
	}

	denials := map[string]audit.Event{}
	for _, event := range auditEvents(t, f, orgID) {
		if event.Action == "authz.denied" {
			denials[event.Details.Path] = event
		}
	}
	for _, path := range []string{"/api/v1/orgs/acme/roles", "/api/v1/orgs/acme/projects/web-app/environments/prod/secrets"} {
		event, ok := denials[path]
		if !ok {
			t.Fatalf("no authz.denied event for %s; events=%+v", path, denials)
		}
		if event.Actor.ID != identityID || event.Actor.Kind != "machine" {
			t.Fatalf("denial %s attributed to %+v, want machine %s", path, event.Actor, identityID)
		}
		if event.Details.Reason != "permission_denied" {
			t.Fatalf("denial %s reason = %q", path, event.Details.Reason)
		}
		if event.Resource.Type != "route" || event.Resource.Name == "" {
			t.Fatalf("denial %s resource = %+v", path, event.Resource)
		}
	}
	if err := f.st.VerifyAuditChain(context.Background(), orgID); err != nil {
		t.Fatalf("chain invalid after denial events: %v", err)
	}
}

// TestScopeUnresolvedDenialAudited checks that a denial produced because the
// request references a scope the server cannot resolve (here: a project that
// does not exist in the org) is audited under the org that does exist.
func TestScopeUnresolvedDenialAudited(t *testing.T) {
	f := newFixture(t)
	owner, setup := f.setup(t)
	orgID := setup.Orgs[0].ID

	rec := owner.request(http.MethodGet, "/api/v1/orgs/acme/projects/nope-not-here/environments/dev/secrets", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unknown project = %d body=%s", rec.Code, rec.Body)
	}
	var found *audit.Event
	events := auditEvents(t, f, orgID)
	for i := range events {
		if events[i].Action == "authz.denied" {
			found = &events[i]
		}
	}
	if found == nil {
		t.Fatal("scope-unresolved denial was not audited")
	}
	if found.Details.Reason != "scope_unresolved" {
		t.Fatalf("reason = %q", found.Details.Reason)
	}
	if found.Actor.ID == "" || found.Actor.Kind != "user" {
		t.Fatalf("actor = %+v", found.Actor)
	}
}

// TestBearerHeaderTakesPriorityOverCookie covers issue #103: when both a
// session cookie and an Authorization bearer are present, the bearer is the
// only accepted credential. An invalid bearer fails with 401 instead of
// silently acting as the session, and a valid machine token acts as itself.
func TestBearerHeaderTakesPriorityOverCookie(t *testing.T) {
	f := newFixture(t)
	owner, setup := f.setup(t)
	orgID := setup.Orgs[0].ID
	// The denial made under the mixed credential is attributed to the token,
	// not to the session that was also present.
	identityID, token := newDeveloperToken(t, owner, "prio-ci")

	devURL := "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets"
	prodURL := "/api/v1/orgs/acme/projects/web-app/environments/prod/secrets"

	// Control: cookie-only works as the owner session.
	if rec := owner.request(http.MethodGet, prodURL, nil); rec.Code != http.StatusOK {
		t.Fatalf("cookie-only prod read = %d body=%s", rec.Code, rec.Body)
	}

	// Cookie + broken bearer: must be 401, never served from the session.
	broken := token[:len(token)-1]
	if broken[len(broken)-1] == '0' {
		broken = broken[:len(broken)-1] + "1"
	} else {
		broken = broken[:len(broken)-1] + "0"
	}
	if rec := owner.requestHeaders(http.MethodGet, devURL, nil,
		map[string]string{"Authorization": "Bearer " + broken}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie + invalid bearer = %d, want 401; body=%s", rec.Code, rec.Body)
	}

	// Cookie + valid machine token scoped to dev: the token's identity acts,
	// so production is denied even though the session could read it.
	if rec := owner.requestHeaders(http.MethodGet, prodURL, nil,
		map[string]string{"Authorization": "Bearer " + token}); rec.Code != http.StatusForbidden {
		t.Fatalf("cookie + scoped bearer = %d, want 403 (token identity acts); body=%s", rec.Code, rec.Body)
	}
	if rec := owner.requestHeaders(http.MethodGet, devURL, nil,
		map[string]string{"Authorization": "Bearer " + token}); rec.Code != http.StatusOK {
		t.Fatalf("cookie + in-scope bearer = %d, want 200", rec.Code)
	}

	// Denials made under the mixed credential must be attributed to the token
	// identity, not to the session that was present alongside it.
	attributed := false
	for _, event := range auditEvents(t, f, orgID) {
		if event.Action == "authz.denied" && event.Details.Path == prodURL {
			if event.Actor.ID != identityID || event.Actor.Kind != "machine" {
				t.Fatalf("mixed-credential denial attributed to %+v, want machine %s", event.Actor, identityID)
			}
			attributed = true
		}
	}
	if !attributed {
		t.Fatal("mixed-credential denial was not audited")
	}
}

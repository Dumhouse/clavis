package server_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// rotateToken mints a fresh token for the identity, returning the HTTP record.
func rotateToken(t *testing.T, owner *apiClient, id string, body map[string]any) *int {
	t.Helper()
	rec := owner.requestHeaders(http.MethodPost, "/api/v1/orgs/acme/identities/"+id+"/tokens", body,
		map[string]string{"X-Clavis-Reauth": owner.reauth("correct horse battery staple")})
	return &rec.Code
}

// TestIdentityTokenTTLOnlySupportedSpellings covers F5: ttl_seconds and
// expires_in_days set the token lifetime (clamped by the service), while the
// previously silent-ignored spellings (ttl, expires_at) are rejected with 422.
func TestIdentityTokenTTLOnlySupportedSpellings(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)

	created := owner.request(http.MethodPost, "/api/v1/orgs/acme/identities", map[string]any{
		"name": "ttl-ci", "type": "machine", "role": "Developer",
		"project": "web-app", "environment": "dev",
	})
	if created.Code != http.StatusCreated {
		t.Fatalf("create identity = %d body=%s", created.Code, created.Body)
	}
	id := decode[struct {
		Identity struct {
			ID string `json:"id"`
		} `json:"identity"`
	}](t, created).Identity.ID

	expiresAt := func() time.Time {
		tokens, err := f.st.ListTokensForIdentity(context.Background(), id)
		if err != nil || len(tokens) == 0 {
			t.Fatalf("list tokens: %v (%d)", err, len(tokens))
		}
		return *tokens[0].ExpiresAt
	}

	// Supported spelling: ttl_seconds of 60 rounds up to a 1-day token.
	if code := rotateToken(t, owner, id, map[string]any{"ttl_seconds": 60}); *code != http.StatusCreated {
		t.Fatalf("ttl_seconds rotate = %d", *code)
	}
	if d := time.Until(expiresAt()); d <= 0 || d > 26*time.Hour {
		t.Fatalf("ttl_seconds token expires in %v, want ~24h", d)
	}

	// expires_in_days is honored within the service clamp.
	if code := rotateToken(t, owner, id, map[string]any{"expires_in_days": 30}); *code != http.StatusCreated {
		t.Fatalf("expires_in_days rotate = %d", *code)
	}
	if d := time.Until(expiresAt()); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("expires_in_days=30 token expires in %v, want ~30d", d)
	}

	// Unsupported spellings must 422, not silently give +90 days.
	for _, field := range []string{"ttl", "expires_at"} {
		if code := rotateToken(t, owner, id, map[string]any{field: "60s"}); *code != http.StatusUnprocessableEntity {
			t.Fatalf("%s rotate = %d, want 422", field, *code)
		}
	}
}

// TestAgentIdentityRejectsCustomRole covers F11: requesting a role for an
// agent identity used to be silently replaced by the built-in Agent role; it
// is now a 422 pointing at machine identities.
func TestAgentIdentityRejectsCustomRole(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)

	rec := owner.request(http.MethodPost, "/api/v1/orgs/acme/identities", map[string]any{
		"name": "agent-wants-dev", "type": "agent", "role": "Developer",
	})
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Agent role") {
		t.Fatalf("agent + custom role = %d body=%s, want 422", rec.Code, rec.Body)
	}

	// Explicit Agent role and omitted role both still work.
	for name, body := range map[string]map[string]any{
		"explicit": {"name": "agent-explicit", "type": "agent", "role": "Agent"},
		"omitted":  {"name": "agent-omitted", "type": "agent"},
	} {
		if rec := owner.request(http.MethodPost, "/api/v1/orgs/acme/identities", body); rec.Code != http.StatusCreated {
			t.Fatalf("agent create (%s) = %d body=%s", name, rec.Code, rec.Body)
		}
	}
}

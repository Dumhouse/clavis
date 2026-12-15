package server_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestListEnvironments(t *testing.T) {
	f := newFixture(t)
	c, _ := f.setup(t)

	rec := c.request(http.MethodGet, "/api/v1/orgs/acme/projects/web-app/environments", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list environments status = %d body=%s", rec.Code, rec.Body)
	}
	var out struct {
		Environments []struct {
			Slug string `json:"slug"`
		} `json:"environments"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	// setup creates the project with the default environment trio.
	if len(out.Environments) != 3 {
		t.Fatalf("environments = %+v, want 3", out.Environments)
	}
	slugs := map[string]bool{}
	for _, e := range out.Environments {
		slugs[e.Slug] = true
	}
	for _, want := range []string{"dev", "staging", "prod"} {
		if !slugs[want] {
			t.Fatalf("environment %q missing from list: %+v", want, out.Environments)
		}
	}

	// Unknown project → fail-closed 403 (existence is not leaked), not the
	// SPA catch-all.
	rec = c.request(http.MethodGet, "/api/v1/orgs/acme/projects/nope/environments", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unknown project status = %d body=%s", rec.Code, rec.Body)
	}

	// Unauthenticated caller → 401.
	anon := &apiClient{t: t, h: f.srv.Handler()}
	rec = anon.request(http.MethodGet, "/api/v1/orgs/acme/projects/web-app/environments", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d body=%s", rec.Code, rec.Body)
	}
}

func TestMethodNotAllowedIncludesAllowHeader(t *testing.T) {
	f := newFixture(t)
	c, _ := f.setup(t)

	// Registered path, wrong method → 405 + Allow (RFC 9110 §15.5.5).
	rec := c.request(http.MethodPatch, "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PATCH secrets status = %d body=%s", rec.Code, rec.Body)
	}
	allow := rec.Header().Get("Allow")
	if !strings.Contains(allow, "POST") {
		t.Fatalf("Allow header = %q, want it to contain POST", allow)
	}

	// Unknown /api path, wrong method → 405 + Allow limited to GET/HEAD.
	rec = c.request(http.MethodPost, "/api/v1/no-such-endpoint", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST unknown path status = %d body=%s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Allow"); !strings.Contains(got, "GET") {
		t.Fatalf("Allow header = %q, want it to contain GET", got)
	}
}

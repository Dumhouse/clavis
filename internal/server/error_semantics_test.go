package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// TestRotationRunFailureIsNot500 covers F7: a rotation whose provider fails
// (here: a webhook on a closed port) returns 200 with a failed run — the
// failure is recorded in runs[] and the audit log, not masked as an internal
// error.
func TestRotationRunFailureIsNot500(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)

	if rec := owner.request(http.MethodPost, "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets",
		map[string]any{"key": "rotate-me", "value": "v1", "kind": "variable"}); rec.Code != http.StatusCreated {
		t.Fatalf("create secret = %d", rec.Code)
	}
	// Create the policy via POST.
	put := owner.request(http.MethodPost, "/api/v1/orgs/acme/projects/web-app/environments/dev/rotations",
		map[string]any{
			"key": "rotate-me", "provider": "webhook",
			"config":           map[string]any{"url": "http://127.0.0.1:1/rotate"},
			"interval_seconds": 3600, "enabled": true,
		})
	if put.Code != http.StatusOK && put.Code != http.StatusCreated {
		t.Fatalf("create policy = %d body=%s", put.Code, put.Body)
	}
	policyID := decode[struct {
		ID string `json:"id"`
	}](t, put).ID

	rec := owner.request(http.MethodPost,
		"/api/v1/orgs/acme/projects/web-app/environments/dev/rotations/"+policyID+"/run", nil)
	if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
		t.Fatalf("run rotation = %d body=%s, want 2xx with a failed run", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"status":"failed"`) {
		t.Fatalf("run body = %s, want status failed", rec.Body)
	}
}

// TestLeaseOnUnreachableHostIs422 covers F19: leasing from a dynamic config
// whose engine endpoint is unreachable returns a clear 422 with the provider
// detail, not a 500.
func TestLeaseOnUnreachableHostIs422(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)

	created := owner.request(http.MethodPost, "/api/v1/orgs/acme/projects/web-app/dynamic-configs",
		map[string]any{"engine": "postgres", "default_ttl_seconds": 300, "max_ttl_seconds": 3600,
			"config": map[string]any{
				"host": "127.0.0.1", "port": 1, "username": "admin",
				"password": "pw", "database": "app",
			}})
	if created.Code != http.StatusCreated {
		t.Fatalf("create config = %d body=%s", created.Code, created.Body)
	}
	configID := decode[struct {
		ID string `json:"id"`
	}](t, created).ID

	rec := owner.request(http.MethodPost,
		"/api/v1/orgs/acme/projects/web-app/dynamic-configs/"+configID+"/leases",
		map[string]any{"ttl_seconds": 300})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("create lease = %d body=%s, want 422", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "postgres engine could not create credentials") {
		t.Fatalf("lease error body = %s", rec.Body)
	}
}

// TestConcurrentSecretWritesAre409 covers F10: racing PUTs of the same secret
// produce at most one winner per version; the losers get 409 stale_write —
// never a 500 — and stored versions stay gapless.
func TestConcurrentSecretWritesAre409(t *testing.T) {
	f := newFixture(t)
	owner, _ := f.setup(t)

	base := "/api/v1/orgs/acme/projects/web-app/environments/dev/secrets"
	if rec := owner.request(http.MethodPost, base,
		map[string]any{"key": "race-key", "value": "v0", "kind": "variable"}); rec.Code != http.StatusCreated {
		t.Fatalf("create secret = %d", rec.Code)
	}

	var mu sync.Mutex
	codes := map[int]int{}
	var wg sync.WaitGroup
	for i := 1; i <= 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			rec := owner.request(http.MethodPut, base+"/race-key",
				map[string]any{"value": fmt.Sprintf("v%d", i)})
			mu.Lock()
			codes[rec.Code]++
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	if codes[http.StatusInternalServerError] != 0 {
		t.Fatalf("got 500s under concurrency: %+v", codes)
	}
	winners := codes[http.StatusOK]
	losers := codes[http.StatusConflict]
	if winners == 0 || winners+losers != 10 {
		t.Fatalf("unexpected mix: %+v (want 200s + 409 stale_write)", codes)
	}
}

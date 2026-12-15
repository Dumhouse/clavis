package cli

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func rmAllServer(t *testing.T, envType string, failKey string) (*httptest.Server, *[]string) {
	t.Helper()
	var mu sync.Mutex
	deleted := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		base := "/api/v1/orgs/acme/projects/web"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == base:
			_, _ = fmt.Fprintf(w, `{"environments":[{"slug":"dev","type":%q}]}`, envType)
		case r.Method == http.MethodGet && r.URL.Path == base+"/environments/dev/secrets":
			_, _ = fmt.Fprint(w, `{"secrets":[{"key":"A"},{"key":"B"},{"key":"SHARED","inherited":true}]}`)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, base+"/environments/dev/secrets/"):
			key := strings.TrimPrefix(r.URL.Path, base+"/environments/dev/secrets/")
			if key == failKey {
				http.Error(w, `{"title":"boom"}`, http.StatusInternalServerError)
				return
			}
			mu.Lock()
			deleted = append(deleted, key)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, &deleted
}

func runRmAll(t *testing.T, server *httptest.Server, input string, extra ...string) error {
	t.Helper()
	t.Setenv("CLAVIS_TOKEN", "t")
	old := stdin
	stdin = bufio.NewReader(strings.NewReader(input))
	t.Cleanup(func() { stdin = old })
	cmd := NewRootCommand()
	args := []string{"secrets", "rm", "--all", "--server", server.URL, "--org", "acme", "--project", "web", "--env", "dev"}
	cmd.SetArgs(append(args, extra...))
	return cmd.Execute()
}

func TestSecretsRmAllDeletesLocalKeysOnly(t *testing.T) {
	server, deleted := rmAllServer(t, "development", "")
	if err := runRmAll(t, server, "", "--yes"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*deleted, ","); got != "A,B" {
		t.Fatalf("deleted = %q, want A,B (inherited keys stay)", got)
	}
}

func TestSecretsRmAllNeedsTerminalOrYes(t *testing.T) {
	server, deleted := rmAllServer(t, "development", "")
	err := runRmAll(t, server, "")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("err = %v", err)
	}
	if len(*deleted) != 0 {
		t.Fatalf("deleted without confirmation: %v", *deleted)
	}
}

func TestSecretsRmAllReportsFailuresAndContinues(t *testing.T) {
	server, deleted := rmAllServer(t, "development", "A")
	err := runRmAll(t, server, "", "--yes")
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(*deleted, ",") != "B" {
		t.Fatalf("deleted = %v", *deleted)
	}
}

func TestSecretsRmRejectsKeyWithAll(t *testing.T) {
	server, _ := rmAllServer(t, "development", "")
	err := runRmAll(t, server, "", "KEY")
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("err = %v", err)
	}
}

func TestSecretsRmNeedsKeyOrAll(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "t")
	cmd := NewRootCommand()
	cmd.SetArgs([]string{"secrets", "rm", "--server", "http://127.0.0.1:1", "--org", "a", "--project", "b", "--env", "dev"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--all") {
		t.Fatalf("err = %v", err)
	}
}

func TestSecretsRmAllDryRunChangesNothing(t *testing.T) {
	server, deleted := rmAllServer(t, "development", "")
	if err := runRmAll(t, server, "", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if len(*deleted) != 0 {
		t.Fatalf("dry run deleted %v", *deleted)
	}
}

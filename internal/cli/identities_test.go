package cli

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAskIdentityOptionsAsksOnlyForMissingFlags(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/orgs/acme/roles":
			_, _ = fmt.Fprint(w, `{"roles":[{"name":"Developer","builtin":true},{"name":"Deployer","builtin":false}]}`)
		case "/api/v1/orgs/acme/projects":
			_, _ = fmt.Fprint(w, `{"projects":[{"slug":"web","name":"Web"}]}`)
		case "/api/v1/orgs/acme/projects/web":
			_, _ = fmt.Fprint(w, `{"environments":[{"slug":"dev","type":"development"},{"slug":"prod","type":"production"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("CLAVIS_TOKEN", "t")
	old := stdin
	// name, role 5 (custom Deployer), project 2 (web), environment 3 (prod)
	stdin = bufio.NewReader(strings.NewReader("deploy-bot\n5\n2\n3\n"))
	t.Cleanup(func() { stdin = old })

	opts := &Options{ServerURL: server.URL, Org: "acme"}
	resolved, err := opts.resolveContext(false)
	if err != nil {
		t.Fatal(err)
	}
	c, err := resolved.newClient()
	if err != nil {
		t.Fatal(err)
	}
	cmd := newIdentitiesCreateCommand(opts)
	cmd.SetContext(context.Background())
	got, err := askIdentityOptions(cmd, c, resolved, identityAnswers{})
	if err != nil {
		t.Fatal(err)
	}
	want := identityAnswers{Name: "deploy-bot", Role: "Deployer", Project: "web", Environment: "prod"}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	// Flags that were passed are never asked about again.
	if err := cmd.Flags().Set("role", "Viewer"); err != nil {
		t.Fatal(err)
	}
	stdin = bufio.NewReader(strings.NewReader("")) // any question would hit EOF
	got, err = askIdentityOptions(cmd, c, resolved, identityAnswers{Name: "x", Role: "Viewer", Project: "web", Environment: "dev"})
	if err == nil {
		// project and identity-env flags were not marked changed, so they are asked and fail on EOF.
		t.Fatalf("expected a prompt for unset flags, got %+v", got)
	}
}

func TestIdentitiesCreateScriptsNeedAName(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "t")
	cmd := NewRootCommand()
	cmd.SetArgs([]string{"identities", "create", "--server", "http://127.0.0.1:1", "--org", "acme"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "pass a name") {
		t.Fatalf("err = %v", err)
	}
}

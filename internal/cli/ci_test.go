package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseGitRemote(t *testing.T) {
	cases := []struct{ remote, provider, want string }{
		{"git@github.com:acme/web.git", "github", "acme/web"},
		{"https://github.com/acme/web", "github", "acme/web"},
		{"https://github.com/acme/web.git", "github", "acme/web"},
		{"git@gitlab.com:group/sub/project.git", "gitlab", "group/sub/project"},
		{"git@github.com:a/b/c.git", "github", ""},
		{"not a remote", "github", ""},
	}
	for _, tc := range cases {
		if got := parseGitRemote(tc.remote, tc.provider); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.remote, got, tc.want)
		}
	}
}

func TestCIWorkflowSnippets(t *testing.T) {
	r := &resolvedContext{Server: "https://clavis.example.com", Org: "acme", Project: "web"}
	in := ciSetupOptions{Provider: "github", Name: "github-acme-web", Environment: "staging"}
	gh := ciWorkflow(in, r)
	for _, want := range []string{"id-token: write", "audience=clavis", "/api/v1/auth/oidc", `\"identity\":\"github-acme-web\"`, "CLAVIS_ENV: staging", "::add-mask::"} {
		if !strings.Contains(gh, want) {
			t.Errorf("github oidc snippet missing %q:\n%s", want, gh)
		}
	}
	in.Provider = "gitlab"
	gl := ciWorkflow(in, r)
	if !strings.Contains(gl, "id_tokens:") || !strings.Contains(gl, "$CLAVIS_OIDC_TOKEN") {
		t.Errorf("gitlab oidc snippet:\n%s", gl)
	}
	in.StaticToken = true
	if static := ciWorkflow(in, r); !strings.Contains(static, "CLAVIS_TOKEN comes from") || strings.Contains(static, "id_tokens") {
		t.Errorf("gitlab static snippet:\n%s", static)
	}
	in.Provider = "github"
	if static := ciWorkflow(in, r); !strings.Contains(static, "secrets.CLAVIS_TOKEN") || strings.Contains(static, "id-token") {
		t.Errorf("github static snippet:\n%s", static)
	}
}

func TestCISetupCreatesOIDCIdentityForTheRepo(t *testing.T) {
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/orgs/acme/identities" {
			_ = json.NewDecoder(r.Body).Decode(&body)
			_, _ = fmt.Fprint(w, `{"identity":{"name":"github-acme-web","role":"Developer"}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	t.Setenv("CLAVIS_TOKEN", "t")
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"ci", "setup", "github", "--repo", "acme/web", "--branch", "main",
		"--server", server.URL, "--org", "acme", "--project", "web", "--env", "staging", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if body["project"] != "web" || body["environment"] != "staging" || body["role"] != "Developer" {
		t.Fatalf("scope = %v", body)
	}
	trust, ok := body["oidc"].(map[string]any)
	if !ok || !strings.Contains(fmt.Sprint(trust), "acme/web") || !strings.Contains(fmt.Sprint(trust), "refs/heads/main") {
		t.Fatalf("oidc trust = %v", body["oidc"])
	}
}

func TestCISetupScriptsNeedProviderAndRepo(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "t")
	for _, args := range [][]string{
		{"ci", "setup"},
		{"ci", "setup", "bitbucket", "--repo", "a/b"},
	} {
		cmd := NewRootCommand()
		cmd.SetArgs(append(args, "--server", "http://127.0.0.1:1", "--org", "acme", "--project", "web"))
		if err := cmd.Execute(); err == nil {
			t.Errorf("%v: expected an error", args)
		}
	}
}

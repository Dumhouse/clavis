package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/dumhouse/clavis/pkg/problem"
)

func TestFriendlyAPIErrorForExpiredLogin(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "")
	opts := &Options{ServerURL: "https://clavis.example.com"}
	err := fmt.Errorf("wrapped: %w", problem.New(401, "unauthorized", "Unauthorized", "Sign in to continue."))
	got := friendlyAPIError(err, opts)
	if !strings.Contains(got, "clavis login") || !strings.Contains(got, "clavis.example.com") {
		t.Fatalf("message = %q", got)
	}
	t.Setenv("CLAVIS_TOKEN", "abc")
	if got := friendlyAPIError(err, opts); !strings.Contains(got, "CLAVIS_TOKEN") {
		t.Fatalf("token message = %q", got)
	}
	if got := friendlyAPIError(problem.New(404, "not_found", "Not found", ""), opts); got != "" {
		t.Fatalf("404 rewritten: %q", got)
	}
}

func TestUnreachableFixExplainsWhy(t *testing.T) {
	if got := unreachableFix(syscall.ECONNREFUSED); !strings.Contains(got, "nothing is listening") {
		t.Fatalf("refused: %q", got)
	}
	if got := unreachableFix(syscall.EHOSTUNREACH); !strings.Contains(got, "No route") {
		t.Fatalf("unreachable: %q", got)
	}
}

func TestHelpAllPrintsWholeReference(t *testing.T) {
	var out bytes.Buffer
	cmd := NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"help", "--all"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"# Clavis CLI reference", "### clavis setup", "### clavis secrets mv", "### clavis orgs create"} {
		if !strings.Contains(text, want) {
			t.Errorf("help --all is missing %q", want)
		}
	}
	if strings.Contains(text, "<div") || strings.Contains(text, "\x1b[") {
		t.Error("help --all must be plain markdown")
	}

	out.Reset()
	cmd = NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"help", "--all", "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var ref Reference
	if err := json.Unmarshal(out.Bytes(), &ref); err != nil || len(ref.Commands) == 0 {
		t.Fatalf("help --all --json: %v", err)
	}
}

func TestIdentityOnlyEnvIsAnAliasForIdentityEnv(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/orgs/acme/identities" {
			_ = json.NewDecoder(r.Body).Decode(&got)
			_, _ = fmt.Fprint(w, `{"identity":{"name":"bot","role":"Developer"},"token":"clv_mt_x"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	t.Setenv("CLAVIS_TOKEN", "t")
	for _, flag := range []string{"--only-env", "--identity-env"} {
		got = nil
		cmd := NewRootCommand()
		cmd.SetArgs([]string{"identities", "create", "bot", "--server", server.URL, "--org", "acme", "--role", "Developer", "--project", "web", flag, "prod", "--json"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		if got["environment"] != "prod" {
			t.Fatalf("%s: environment = %v", flag, got["environment"])
		}
	}
}

func TestOrgsCreateAndList(t *testing.T) {
	var posted map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/orgs":
			_ = json.NewDecoder(r.Body).Decode(&posted)
			_, _ = fmt.Fprint(w, `{"slug":"acme-inc","name":"Acme Inc"}`)
		case "GET /api/v1/orgs":
			_, _ = fmt.Fprint(w, `{"orgs":[{"slug":"acme-inc","name":"Acme Inc","role":"Owner"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	t.Setenv("CLAVIS_TOKEN", "t")
	run := func(args ...string) string {
		var out bytes.Buffer
		cmd := NewRootCommand()
		cmd.SetOut(&out)
		cmd.SetArgs(append(args, "--server", server.URL, "--json"))
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	run("orgs", "create", "Acme Inc")
	if posted["slug"] != "acme-inc" || posted["name"] != "Acme Inc" {
		t.Fatalf("posted = %v", posted)
	}
	cmd := NewRootCommand()
	cmd.SetArgs([]string{"orgs", "create", "--server", server.URL})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "pass a name") {
		t.Fatalf("no name: %v", err)
	}
}

func mvServer(t *testing.T) (*httptest.Server, func() map[string][]string) {
	t.Helper()
	var mu sync.Mutex
	state := map[string][]string{"dev": {"A", "B"}, "prod": {}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		base := "/api/v1/orgs/acme/projects/web"
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == base:
			_, _ = fmt.Fprint(w, `{"environments":[{"slug":"dev","type":"development"},{"slug":"prod","type":"development"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == base+"/environments/dev/secrets":
			_, _ = fmt.Fprint(w, `{"secrets":[{"key":"A"},{"key":"B"}]}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, base+"/environments/dev/secrets/"):
			key := strings.TrimPrefix(r.URL.Path, base+"/environments/dev/secrets/")
			_ = json.NewEncoder(w).Encode(map[string]string{"key": key, "value": "v-" + key, "kind": "secret"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, base+"/environments/prod/secrets/"):
			http.Error(w, `{"title":"Not found","status":404}`, http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == base+"/environments/prod/secrets":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			state["prod"] = append(state["prod"], body["key"]+"="+body["value"])
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"key":%q,"version":1}`, body["key"])
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, base+"/environments/dev/secrets/"):
			key := strings.TrimPrefix(r.URL.Path, base+"/environments/dev/secrets/")
			rest := state["dev"][:0:0]
			for _, k := range state["dev"] {
				if k != key {
					rest = append(rest, k)
				}
			}
			state["dev"] = rest
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server, func() map[string][]string { mu.Lock(); defer mu.Unlock(); return state }
}

func runMv(t *testing.T, server *httptest.Server, args ...string) error {
	t.Helper()
	t.Setenv("CLAVIS_TOKEN", "t")
	cmd := NewRootCommand()
	base := []string{"secrets", "mv", "--server", server.URL, "--org", "acme", "--project", "web", "--yes"}
	cmd.SetArgs(append(base, args...))
	return cmd.Execute()
}

func TestSecretsMvMovesAllToTargetAndClearsSource(t *testing.T) {
	server, snapshot := mvServer(t)
	if err := runMv(t, server, "--all", "--from", "dev", "--to", "prod"); err != nil {
		t.Fatal(err)
	}
	state := snapshot()
	if strings.Join(state["prod"], ",") != "A=v-A,B=v-B" {
		t.Fatalf("prod = %v", state["prod"])
	}
	if len(state["dev"]) != 0 {
		t.Fatalf("dev still has %v", state["dev"])
	}
}

func TestSecretsMvCopyKeepsSource(t *testing.T) {
	server, snapshot := mvServer(t)
	if err := runMv(t, server, "A", "--from", "dev", "--to", "prod", "--copy"); err != nil {
		t.Fatal(err)
	}
	state := snapshot()
	if strings.Join(state["prod"], ",") != "A=v-A" || len(state["dev"]) != 2 {
		t.Fatalf("state = %v", state)
	}
}

func TestSecretsMvValidatesArguments(t *testing.T) {
	server, _ := mvServer(t)
	for name, args := range map[string][]string{
		"no target":    {"A", "--from", "dev"},
		"same env":     {"A", "--from", "dev", "--to", "dev"},
		"no keys":      {"--from", "dev", "--to", "prod"},
		"keys and all": {"A", "--all", "--from", "dev", "--to", "prod"},
	} {
		if err := runMv(t, server, args...); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestSecretsMvDryRunChangesNothing(t *testing.T) {
	server, snapshot := mvServer(t)
	if err := runMv(t, server, "--all", "--from", "dev", "--to", "prod", "--dry-run"); err != nil {
		t.Fatal(err)
	}
	state := snapshot()
	if len(state["prod"]) != 0 || len(state["dev"]) != 2 {
		t.Fatalf("dry run changed state: %v", state)
	}
}

func TestDoctorFixFor(t *testing.T) {
	cases := []struct {
		check doctorCheck
		want  string
	}{
		{doctorCheck{Name: "Commit hook", Status: doctorWarn, Fix: "clavis scan --install-hook"}, "hook"},
		{doctorCheck{Name: "Commit hook", Status: doctorOK}, ""},
		{doctorCheck{Name: ".clavis.yaml", Status: doctorWarn, Detail: "none in this folder or its parents"}, "setup"},
		{doctorCheck{Name: ".clavis.yaml", Status: doctorOK, Detail: "/x/.clavis.yaml"}, ""},
		{doctorCheck{Name: "Credential", Status: doctorFail, Detail: "not signed in to https://x"}, "login"},
		{doctorCheck{Name: "Certificate", Status: doctorFail}, "trust"},
		{doctorCheck{Name: "Reachable", Status: doctorFail}, ""},
	}
	for _, tc := range cases {
		if got := doctorFixFor(tc.check); got != tc.want {
			t.Errorf("%s (%v): got %q, want %q", tc.check.Name, tc.check.Status, got, tc.want)
		}
	}
}

func TestDoctorFixNeedsTerminal(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "t")
	cmd := NewRootCommand()
	cmd.SetArgs([]string{"doctor", "--fix", "--server", "http://127.0.0.1:1"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "needs a terminal") {
		t.Fatalf("err = %v", err)
	}
}

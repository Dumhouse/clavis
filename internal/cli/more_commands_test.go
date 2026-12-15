package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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

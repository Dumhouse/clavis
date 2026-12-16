package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
)

func TestDotenvCandidatesSkipsTemplates(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{".env", ".env.local", ".env.example", ".env.sample", "README.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("A=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for _, path := range dotenvCandidates(dir) {
		got = append(got, filepath.Base(path))
	}
	if strings.Join(got, ",") != ".env,.env.local" {
		t.Fatalf("candidates = %v", got)
	}
}

func TestSetupNeedsTerminal(t *testing.T) {
	cmd := NewRootCommand()
	cmd.SetArgs([]string{"setup"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "needs a terminal") {
		t.Fatalf("setup without a terminal: %v", err)
	}
}

func TestSetupGuidesFirstRunToExistingServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/me" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"user":{"name":"Test user"}}`)
	}))
	t.Cleanup(server.Close)
	t.Chdir(t.TempDir())
	t.Setenv("CLAVIS_SERVER", "")
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAVIS_TOKEN", "test-token")
	oldIn := stdin
	stdin = bufio.NewReader(strings.NewReader("\n" + server.URL + "/invite?token=test-token\n"))
	t.Cleanup(func() { stdin = oldIn })
	var help bytes.Buffer
	opts := &Options{Output: NewTestOutput(&help, &help, false, false)}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	if err := ensureSignedIn(cmd, opts); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(help.String(), "Ask the person who invited you") {
		t.Fatalf("setup did not explain how to find the URL: %q", help.String())
	}
	if opts.ServerURL != server.URL || !strings.Contains(help.String(), "Signed in to "+server.URL) {
		t.Fatalf("setup did not connect directly to the chosen server: %q, %q", opts.ServerURL, help.String())
	}
}

func TestSetupGuidesWrongWebsite(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, "<html>Unrelated website</html>")
	}))
	t.Cleanup(server.Close)
	t.Chdir(t.TempDir())
	t.Setenv("CLAVIS_TOKEN", "")
	oldIn := stdin
	stdin = bufio.NewReader(strings.NewReader("3\n"))
	t.Cleanup(func() { stdin = oldIn })
	var help bytes.Buffer
	opts := &Options{ServerURL: server.URL, Output: NewTestOutput(&help, &help, false, false)}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	if err := ensureSignedIn(cmd, opts); !errors.Is(err, errSetupCanceled) {
		t.Fatalf("setup failed instead of offering recovery: %v", err)
	}
	got := help.String()
	if !strings.Contains(got, "Clavis sign-in page") || !strings.Contains(got, "ask your administrator") || strings.Contains(got, "decode response") {
		t.Fatalf("wrong website guidance: %q", got)
	}
}

func TestSetupGuidesUnclaimedServer(t *testing.T) {
	var checks atomic.Int32
	var deviceRequested atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/setup/status":
			_, _ = fmt.Fprintf(w, `{"required":%t}`, checks.Add(1) == 1)
		case "/api/v1/auth/device/code":
			deviceRequested.Store(true)
			http.Error(w, "test ends before browser sign-in", http.StatusBadRequest)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Chdir(t.TempDir())
	t.Setenv("CLAVIS_TOKEN", "")
	oldIn := stdin
	stdin = bufio.NewReader(strings.NewReader("\n")) // Continue after creating the owner.
	t.Cleanup(func() { stdin = oldIn })
	var help bytes.Buffer
	opts := &Options{ServerURL: server.URL, Output: NewTestOutput(&help, &help, false, false)}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	if err := ensureSignedIn(cmd, opts); err == nil || !deviceRequested.Load() || checks.Load() != 2 {
		t.Fatalf("expected the wizard to retry and reach device login: %v", err)
	}
	if got := help.String(); !strings.Contains(got, "needs an owner account") || !strings.Contains(got, server.URL+"/setup") {
		t.Fatalf("missing account setup instructions: %q", got)
	}
}

func TestSetupGuidesUnreachableServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	unreachable := "http://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/me" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"user":{"name":"Test user"}}`)
	}))
	t.Cleanup(server.Close)
	t.Chdir(t.TempDir())
	t.Setenv("CLAVIS_TOKEN", "test-token")
	oldIn := stdin
	stdin = bufio.NewReader(strings.NewReader("2\nhttp://\n" + server.URL + "\n"))
	t.Cleanup(func() { stdin = oldIn })
	var help bytes.Buffer
	opts := &Options{ServerURL: unreachable, Output: NewTestOutput(&help, &help, false, false)}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	if err := ensureSignedIn(cmd, opts); err != nil {
		t.Fatal(err)
	}
	got := help.String()
	if !strings.Contains(got, "clavis server") || !strings.Contains(got, "Enter a complete HTTP or HTTPS") ||
		!strings.Contains(got, "Signed in to "+server.URL) {
		t.Fatalf("missing connection guidance: %q", got)
	}
}

// wizardServer is a fake Clavis API that records the organizations and
// projects the wizard creates.
func wizardServer(t *testing.T, orgs, projects string, created *[]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/orgs":
			_, _ = fmt.Fprint(w, orgs)
		case "POST /api/v1/orgs":
			*created = append(*created, "org")
			_, _ = fmt.Fprint(w, `{"slug":"acme","name":"Acme"}`)
		case "GET /api/v1/orgs/acme/projects":
			_, _ = fmt.Fprint(w, projects)
		case "POST /api/v1/orgs/acme/projects":
			*created = append(*created, "project")
			_, _ = fmt.Fprint(w, `{"slug":"shop","name":"Shop"}`)
		case "GET /api/v1/orgs/acme/projects/shop", "GET /api/v1/orgs/acme/projects/web":
			_, _ = fmt.Fprint(w, `{"environments":[{"slug":"dev","name":"Dev","type":"development"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func runWizardLink(t *testing.T, server *httptest.Server, input string, wizard bool) error {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("CLAVIS_TOKEN", "test-token")
	t.Setenv("CLAVIS_ENV", "dev")
	oldIn, oldInteractive := stdin, isInteractive
	stdin, isInteractive = bufio.NewReader(strings.NewReader(input)), func() bool { return true }
	t.Cleanup(func() { stdin, isInteractive = oldIn, oldInteractive })
	opts := &Options{ServerURL: server.URL}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	_, err := linkProject(cmd, opts, "", wizard)
	return err
}

func TestLinkProjectCreatesOrgAndProjectForNewUser(t *testing.T) {
	var created []string
	server := wizardServer(t, `{"orgs":[]}`, `{"projects":[]}`, &created)
	if err := runWizardLink(t, server, "Acme\nShop\n", true); err != nil {
		t.Fatal(err)
	}
	if strings.Join(created, ",") != "org,project" {
		t.Fatalf("created = %v", created)
	}
	data, err := os.ReadFile(projectConfigName)
	if err != nil || !strings.Contains(string(data), "project: shop") || !strings.Contains(string(data), "org: acme") {
		t.Fatalf("config = %q, %v", data, err)
	}
}

func TestLinkProjectWizardOffersNewProjectEvenWithOne(t *testing.T) {
	var created []string
	orgs := `{"orgs":[{"slug":"acme","name":"Acme"}]}`
	projects := `{"projects":[{"slug":"web","name":"Web"}]}`
	server := wizardServer(t, orgs, projects, &created)
	// Choice 2 is "+ Create a new project…".
	if err := runWizardLink(t, server, "2\nShop\n", true); err != nil {
		t.Fatal(err)
	}
	if strings.Join(created, ",") != "project" {
		t.Fatalf("created = %v", created)
	}
	if data, _ := os.ReadFile(projectConfigName); !strings.Contains(string(data), "project: shop") {
		t.Fatalf("config = %q", data)
	}
}

func TestLinkProjectInitKeepsSingleProjectAutoSelect(t *testing.T) {
	var created []string
	orgs := `{"orgs":[{"slug":"acme","name":"Acme"}]}`
	projects := `{"projects":[{"slug":"web","name":"Web"}]}`
	server := wizardServer(t, orgs, projects, &created)
	if err := runWizardLink(t, server, "", false); err != nil {
		t.Fatal(err)
	}
	if len(created) != 0 {
		t.Fatalf("init created %v", created)
	}
	if data, _ := os.ReadFile(projectConfigName); !strings.Contains(string(data), "project: web") {
		t.Fatalf("config = %q", data)
	}
}

package cli

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

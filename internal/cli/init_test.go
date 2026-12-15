package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestInitHonorsExplicitProject(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CLAVIS_TOKEN", "test-token")
	t.Setenv("CLAVIS_ENV", "dev")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/orgs":
			_, _ = fmt.Fprint(w, `{"orgs":[{"slug":"acme","name":"Acme"}]}`)
		case "/api/v1/orgs/acme/projects":
			_, _ = fmt.Fprint(w, `{"projects":[{"slug":"default","name":"Default"},{"slug":"web","name":"Web"}]}`)
		case "/api/v1/orgs/acme/projects/web":
			_, _ = fmt.Fprint(w, `{"environments":[{"slug":"dev","type":"development"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	run := func(project string) error {
		cmd := NewRootCommand()
		cmd.SetArgs([]string{"init", "--server", server.URL, "--org", "acme", "--project", project})
		return cmd.Execute()
	}
	if err := run("missing"); err == nil || !strings.Contains(err.Error(), `project "missing"`) {
		t.Fatalf("unknown project: %v", err)
	}
	if _, err := os.Stat(projectConfigName); !os.IsNotExist(err) {
		t.Fatalf("invalid project created a config: %v", err)
	}
	if err := run("web"); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := loadProjectConfig(".")
	if err != nil || cfg.Project != "web" {
		t.Fatalf("saved project config: %+v %v", cfg, err)
	}
}

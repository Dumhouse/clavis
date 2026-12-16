package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dumhouse/clavis/pkg/problem"
)

type deviceCodeResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

type whoAmIResponse struct {
	User struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user"`
	Orgs []struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
		Name string `json:"name"`
		Role string `json:"role"`
	} `json:"orgs"`
}

type ownerSetupRequired struct {
	url string
}

func (e *ownerSetupRequired) Error() string {
	return fmt.Sprintf("This Clavis server needs an owner account.\nOpen %s in your browser and create the owner account. If you run the server and need the full link, run clavis setup-token --url from the server's working directory.\nIf someone else runs the server, ask them to finish first-time setup.", e.url)
}

type deviceLoginUnavailable struct {
	server string
}

func (e *deviceLoginUnavailable) Error() string {
	return fmt.Sprintf("Couldn't start Clavis sign-in at %s.\nOpen that address in your browser and check that it shows your team's Clavis sign-in page. If it doesn't, ask your administrator for the correct URL. If it does, ask them to check that CLI sign-in is available.", e.server)
}

func newLoginCommand(opts *Options) *cobra.Command {
	var noBrowser bool
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in with a browser (device code)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := runLogin(cmd, opts, !noBrowser); err != nil {
				return err
			}
			offerSetupAfterLogin(cmd, opts)
			return nil
		},
	}
	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "do not open the browser automatically")
	return cmd
}

func runLogin(cmd *cobra.Command, opts *Options, open bool) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	out := opts.output()
	resolved, err := opts.resolveContext(false)
	if err != nil {
		return err
	}
	if err := ensureServerTrusted(ctx, out, resolved.Server); err != nil {
		return err
	}
	c, err := resolved.newAnonymousClient()
	if err != nil {
		return err
	}

	var setupStatus struct {
		Required bool `json:"required"`
	}
	statusErr := c.Get(ctx, "/api/v1/setup/status", &setupStatus)
	switch {
	case statusErr == nil:
		if setupStatus.Required {
			return &ownerSetupRequired{url: strings.TrimRight(resolved.Server, "/") + "/setup"}
		}
	case friendlyNetworkError(statusErr) != "":
		return statusErr
	default:
		// A missing endpoint or a non-JSON answer means this may not be Clavis;
		// any other server problem should be shown, not hidden.
		var sp *problem.Problem
		if errors.As(statusErr, &sp) && sp.Status != http.StatusNotFound && sp.Status != http.StatusMethodNotAllowed {
			return statusErr
		}
	}

	var start deviceCodeResponse
	if err := c.Post(ctx, "/api/v1/auth/device/code", map[string]any{}, &start); err != nil {
		var p *problem.Problem
		var syntax *json.SyntaxError
		var wrongType *json.UnmarshalTypeError
		// Only blame the address when the setup-status probe did not already
		// prove this is a Clavis server.
		if statusErr != nil && (errors.As(err, &syntax) || errors.As(err, &wrongType) || errors.Is(err, io.EOF) ||
			(errors.As(err, &p) && (p.Status == http.StatusNotFound || p.Status == http.StatusMethodNotAllowed))) {
			return &deviceLoginUnavailable{server: resolved.Server}
		}
		return err
	}
	if start.DeviceCode == "" || start.UserCode == "" || start.VerificationURI == "" {
		return &deviceLoginUnavailable{server: resolved.Server}
	}
	out.Info("")
	out.Info("  Open:  %s", start.VerificationURI)
	out.Info("  Code:  %s", start.UserCode)
	out.Info("")
	out.Info("Waiting for approval…")
	if open {
		openBrowser(start.VerificationURI)
	}

	interval := time.Duration(start.Interval) * time.Second
	if interval < time.Second {
		interval = 2 * time.Second
	}
	if interval > 10*time.Second {
		interval = 10 * time.Second
	}
	deadline := time.Now().Add(time.Duration(start.ExpiresIn) * time.Second)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if time.Now().After(deadline) {
			return errors.New("login timed out. Run `clavis login` again")
		}
		var poll struct {
			Status    string    `json:"status"`
			Token     string    `json:"token"`
			CSRF      string    `json:"csrf_token"`
			ExpiresAt time.Time `json:"expires_at"`
			User      *struct {
				Email string `json:"email"`
				Name  string `json:"name"`
			} `json:"user"`
		}
		if err := c.Post(ctx, "/api/v1/auth/device/token", map[string]string{"device_code": start.DeviceCode}, &poll); err != nil {
			return err
		}
		if poll.Status == "pending" {
			continue
		}
		if poll.Token == "" {
			return errors.New("login was not approved")
		}
		if err := credentialStore().Set(resolved.Server, poll.Token); err != nil {
			return err
		}
		if err := rememberServer(resolved.Server); err != nil {
			out.Warn("Could not remember %s as the default server: %v", resolved.Server, err)
		}
		name := ""
		if poll.User != nil {
			name = poll.User.Name
			if name == "" {
				name = poll.User.Email
			}
		}
		out.Success("Signed in to %s as %s", resolved.Server, name)
		out.Info("Token stored in %s.", credentialStore().Description())
		return nil
	}
}

func openBrowser(target string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	_ = cmd.Start()
}

func newLogoutCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Sign out and delete the saved token",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := opts.output()
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			if resolved.Token != "" {
				if c, err := resolved.newClient(); err == nil {
					_ = c.Post(cmd.Context(), "/api/v1/auth/logout", nil, nil)
				}
			}
			if err := credentialStore().Delete(resolved.Server); err != nil {
				return err
			}
			forgetServer(resolved.Server)
			out.Success("Signed out of %s", resolved.Server)
			return nil
		},
	}
}

func newWhoamiCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show the signed-in user and organizations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := opts.output()
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			c, err := resolved.newClient()
			if err != nil {
				return err
			}
			var me whoAmIResponse
			if err := c.Get(cmd.Context(), "/api/v1/auth/me", &me); err != nil {
				return err
			}
			if opts.JSON {
				return out.PrintJSON(me)
			}
			out.Info("%s <%s>", me.User.Name, me.User.Email)
			out.Info("server: %s", resolved.Server)
			if len(me.Orgs) > 0 {
				rows := make([][]string, 0, len(me.Orgs))
				for _, org := range me.Orgs {
					rows = append(rows, []string{org.Slug, org.Name, org.Role})
				}
				out.Table([]string{"ORG", "NAME", "ROLE"}, rows)
			}
			return nil
		},
	}
}

func newInitCommand(opts *Options) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:     "init",
		Aliases: []string{"link"}, // `link` used to be a separate command doing the same
		Short:   "Link this directory to a project",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := linkProject(cmd, opts, projectName, false)
			return err
		},
	}
	cmd.Flags().StringVar(&projectName, "project-name", "", "create a project with this name if none exist")
	return cmd
}

func newUnlinkCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "unlink",
		Short: "Remove the .clavis.yaml in this directory",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			path := projectConfigName
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("no %s in this directory", projectConfigName)
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			opts.output().Success("Removed %s", path)
			return nil
		},
	}
}

// linkProject picks (or creates) the org, project and environment and writes
// .clavis.yaml. With wizard set it always asks which project to use, so a new
// folder can get a new project, and it leaves the "what next" hints to the
// caller. It returns the context the folder is now linked to.
func linkProject(cmd *cobra.Command, opts *Options, projectName string, wizard bool) (*resolvedContext, error) {
	ctx := cmd.Context()
	out := opts.output()
	resolved, err := opts.resolveContext(false)
	if err != nil {
		return nil, err
	}
	c, err := resolved.newClient()
	if err != nil {
		return nil, err
	}
	canPrompt := isInteractive()

	var orgList struct {
		Orgs []struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		} `json:"orgs"`
	}
	if err := c.Get(ctx, "/api/v1/orgs", &orgList); err != nil {
		return nil, err
	}
	if len(orgList.Orgs) == 0 && !canPrompt {
		return nil, errors.New("you do not belong to an organization yet; create one in the web UI or run `clavis setup` in a terminal")
	}
	orgIdx := indexBySlug(resolved.Org, orgSlugs(orgList.Orgs))
	if orgIdx < 0 {
		switch {
		case len(orgList.Orgs) == 0:
			orgIdx = -1
		case len(orgList.Orgs) == 1:
			orgIdx = 0
		default:
			labels := make([]string, len(orgList.Orgs), len(orgList.Orgs)+1)
			for i, org := range orgList.Orgs {
				labels[i] = fmt.Sprintf("%s (%s)", org.Name, org.Slug)
			}
			if canPrompt {
				labels = append(labels, "+ Create a new organization…")
			}
			orgIdx, err = promptChoice("Organization:", labels, 0)
			if err != nil {
				return nil, err
			}
			if orgIdx >= len(orgList.Orgs) {
				orgIdx = -1
			}
		}
	}
	var orgSlug string
	if orgIdx < 0 {
		if len(orgList.Orgs) == 0 {
			out.Info("You are not in an organization yet. Organizations group your projects and teammates.")
		}
		name, err := promptLine("New organization name: ")
		if err != nil {
			return nil, err
		}
		if name == "" {
			return nil, errors.New("organization name is required")
		}
		var created struct {
			Slug string `json:"slug"`
		}
		if err := c.Post(ctx, "/api/v1/orgs", map[string]string{"name": name, "slug": slugify(name)}, &created); err != nil {
			return nil, err
		}
		out.Success("Created organization %s", created.Slug)
		orgSlug = created.Slug
		orgList.Orgs = nil
	} else {
		orgSlug = orgList.Orgs[orgIdx].Slug
	}

	var projectList struct {
		Projects []struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		} `json:"projects"`
	}
	if len(orgList.Orgs) > 0 || orgIdx >= 0 {
		if err := c.Get(ctx, "/api/v1/orgs/"+url.PathEscape(orgSlug)+"/projects", &projectList); err != nil {
			return nil, err
		}
	}
	if selected := firstNonEmpty(opts.Project, os.Getenv("CLAVIS_PROJECT")); selected != "" && indexBySlug(selected, projectSlugs(projectList.Projects)) < 0 {
		return nil, fmt.Errorf("project %q was not found in organization %q", selected, orgSlug)
	}
	createProject := func(name string) error {
		if name == "" {
			var err error
			name, err = promptLine("New project name: ")
			if err != nil {
				return err
			}
		}
		if name == "" {
			return errors.New("project name is required")
		}
		var created struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		}
		body := map[string]string{"name": name, "slug": slugify(name)}
		if err := c.Post(ctx, "/api/v1/orgs/"+url.PathEscape(orgSlug)+"/projects", body, &created); err != nil {
			return err
		}
		out.Success("Created project %s with its default environments", created.Slug)
		projectList.Projects = append(projectList.Projects, struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		}{Slug: created.Slug, Name: created.Name})
		return nil
	}
	projectIdx := indexBySlug(resolved.Project, projectSlugs(projectList.Projects))
	if projectIdx < 0 {
		switch {
		case len(projectList.Projects) == 0:
			if projectName == "" {
				out.Info("This organization has no projects yet. A project holds the secrets for one app.")
			}
			if err := createProject(projectName); err != nil {
				return nil, err
			}
			projectIdx = 0
		case len(projectList.Projects) == 1 && !wizard:
			projectIdx = 0
		default:
			labels := make([]string, len(projectList.Projects), len(projectList.Projects)+1)
			for i, project := range projectList.Projects {
				labels[i] = fmt.Sprintf("%s (%s)", project.Name, project.Slug)
			}
			if canPrompt {
				labels = append(labels, "+ Create a new project…")
			}
			projectIdx, err = promptChoice("Project:", labels, 0)
			if err != nil {
				return nil, err
			}
			if projectIdx >= len(projectList.Projects) {
				if err := createProject(projectName); err != nil {
					return nil, err
				}
				projectIdx = len(projectList.Projects) - 1
			}
		}
	}
	projectSlug := projectList.Projects[projectIdx].Slug

	var detail struct {
		Environments []struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"environments"`
	}
	if err := c.Get(ctx, "/api/v1/orgs/"+url.PathEscape(orgSlug)+"/projects/"+url.PathEscape(projectSlug), &detail); err != nil {
		return nil, err
	}
	envSlug := "dev"
	if len(detail.Environments) > 0 {
		envs := make([]string, len(detail.Environments))
		for i, env := range detail.Environments {
			envs[i] = env.Slug
		}
		if index := indexBySlug(resolved.Env, envs); index >= 0 {
			envSlug = envs[index]
		} else {
			labels := make([]string, len(detail.Environments))
			for i, env := range detail.Environments {
				labels[i] = fmt.Sprintf("%s (%s, %s)", env.Name, env.Slug, env.Type)
			}
			idx, err := promptChoice("Default environment:", labels, 0)
			if err != nil {
				return nil, err
			}
			envSlug = detail.Environments[idx].Slug
		}
	}

	// Keep a run command the user already chose; otherwise guess one.
	runCommand := ""
	if existing, existingPath, loadErr := loadProjectConfig("."); loadErr == nil && existing != nil && existingPath != "" {
		if abs, _ := filepath.Abs(projectConfigName); abs == existingPath {
			runCommand = existing.Run
		}
	}
	detected := false
	if runCommand == "" {
		runCommand = detectRunCommand(".")
		detected = runCommand != ""
	}

	cfg := &projectConfig{
		Server:  resolved.Server,
		Org:     orgSlug,
		Project: projectSlug,
		Env:     envSlug,
		Path:    "/",
		Cache:   true,
		Run:     runCommand,
	}
	path, err := writeProjectConfig(".", cfg)
	if err != nil {
		return nil, err
	}
	linked := *resolved
	linked.Org, linked.Project, linked.Env = orgSlug, projectSlug, envSlug
	out.Success("Linked this directory to %s/%s (%s)", orgSlug, projectSlug, envSlug)
	out.Info("Wrote %s", path)
	if wizard {
		return &linked, nil
	}
	switch {
	case detected:
		out.Info("Detected your dev command: %s (change run: in %s)", runCommand, projectConfigName)
		out.Info("Next: add secrets in the web app, then start your app with: clavis run")
	case runCommand != "":
		out.Info("Next: clavis run   (starts %s with your secrets)", runCommand)
	default:
		out.Info("Next: clavis run <your command>, for example: clavis run npm run dev")
		out.Info("Tip: set run: <command> in %s and a plain `clavis run` starts it", projectConfigName)
	}
	return &linked, nil
}

func orgSlugs(orgs []struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}) []string {
	out := make([]string, len(orgs))
	for i := range orgs {
		out[i] = orgs[i].Slug
	}
	return out
}

func projectSlugs(projects []struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}) []string {
	out := make([]string, len(projects))
	for i := range projects {
		out[i] = projects[i].Slug
	}
	return out
}

func indexBySlug(slug string, options []string) int {
	if slug == "" {
		return -1
	}
	for i, option := range options {
		if option == slug {
			return i
		}
	}
	return -1
}

func slugify(value string) string {
	out := make([]rune, 0, len(value))
	dash := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			out = append(out, r)
			dash = false
		case r >= 'A' && r <= 'Z':
			out = append(out, r-'A'+'a')
			dash = false
		default:
			if !dash && len(out) > 0 {
				out = append(out, '-')
				dash = true
			}
		}
	}
	return string(out)
}

// offerSetupAfterLogin suggests the guided setup when someone signs in from a
// folder that is not linked to a project yet. It never fails the login.
func offerSetupAfterLogin(cmd *cobra.Command, opts *Options) {
	if opts.JSON || !interactiveTerminal() {
		return
	}
	if _, path, err := loadProjectConfig("."); err != nil || path != "" {
		return
	}
	out := opts.output()
	out.Info("")
	yes, err := confirmDefaultYes("This folder is not linked to a project yet. Set it up now?")
	if err != nil || !yes {
		out.Info("Link it later with: clavis setup")
		return
	}
	if err := setupAfterSignIn(cmd, opts, ""); err != nil {
		out.Warn("Setup stopped: %v. Run `clavis setup` to continue.", err)
	}
}

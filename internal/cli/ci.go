package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"strings"

	"github.com/spf13/cobra"
)

func newCICommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Set up Clavis in CI pipelines",
	}
	cmd.AddCommand(newCISetupCommand(opts))
	return cmd
}

type ciSetupOptions struct {
	Provider    string
	Repo        string
	Branch      string
	Name        string
	Role        string
	Project     string
	Environment string
	Issuer      string
	StaticToken bool
}

func newCISetupCommand(opts *Options) *cobra.Command {
	var in ciSetupOptions
	cmd := &cobra.Command{
		Use:   "setup [github|gitlab]",
		Short: "Create a CI identity and print the pipeline config to paste",
		Long: "Create a machine identity for a GitHub Actions or GitLab CI pipeline and print the\\n" +
			"workflow snippet that uses it. By default the identity trusts the pipeline's own\\n" +
			"short-lived OIDC token, so no long-lived secret is stored in CI; --static-token\\n" +
			"creates a token to paste into the CI secret store instead.\\n\\n" +
			"In a terminal, anything you leave out is asked. In scripts pass --repo and flags.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				in.Provider = args[0]
			}
			return runCISetup(cmd, opts, in)
		},
	}
	cmd.Flags().StringVar(&in.Repo, "repo", "", "repository: owner/name on GitHub, the project path on GitLab (default: from the git remote)")
	cmd.Flags().StringVar(&in.Branch, "branch", "", "only this branch may use the identity (default: any branch; asked in a terminal)")
	cmd.Flags().StringVar(&in.Name, "name", "", "identity name (default: made from the provider and repository)")
	cmd.Flags().StringVar(&in.Role, "role", "", "what the pipeline may do: Viewer, Developer, ... (default Developer)")
	cmd.Flags().StringVar(&in.Environment, "only-env", "", "limit the pipeline to this environment (default: the linked environment)")
	cmd.Flags().StringVar(&in.Issuer, "issuer", "", "OIDC issuer, for a self-hosted GitLab (default https://gitlab.com)")
	cmd.Flags().BoolVar(&in.StaticToken, "static-token", false, "create a token for the CI secret store instead of trusting the pipeline's OIDC token")
	return cmd
}

func runCISetup(cmd *cobra.Command, opts *Options, in ciSetupOptions) error {
	out := opts.output()
	resolved, err := opts.resolveContext(false)
	if err != nil {
		return err
	}
	if resolved.Org == "" || resolved.Project == "" {
		return errors.New("no project context: run `clavis setup` or pass --org and --project")
	}
	c, err := resolved.newClient()
	if err != nil {
		return err
	}
	guided := isInteractive() && !opts.JSON

	if in.Provider == "" {
		if !guided {
			return errors.New("pass the CI system: clavis ci setup github (or gitlab)")
		}
		index, err := promptChoice("Which CI system?", []string{"GitHub Actions", "GitLab CI"}, 0)
		if err != nil {
			return err
		}
		in.Provider = []string{"github", "gitlab"}[index]
	}
	if in.Provider != "github" && in.Provider != "gitlab" {
		return fmt.Errorf("unsupported CI system %q: use github or gitlab", in.Provider)
	}
	if in.Repo == "" {
		in.Repo = repoFromGitRemote(in.Provider)
		if guided {
			prompt := "Repository (owner/name): "
			if in.Repo != "" {
				prompt = fmt.Sprintf("Repository [%s]: ", in.Repo)
			}
			answer, err := promptLine(prompt)
			if err != nil {
				return err
			}
			if answer != "" {
				in.Repo = answer
			}
		}
	}
	if in.Repo == "" && !in.StaticToken {
		return errors.New("pass --repo owner/name so only that repository can use the identity")
	}
	if guided && in.Branch == "" && !in.StaticToken {
		answer, err := promptLine("Only allow one branch? Name it, or press Enter for any branch: ")
		if err != nil {
			return err
		}
		in.Branch = answer
	}
	if in.Environment == "" {
		in.Environment = resolved.Env
	}
	if in.Name == "" {
		in.Name = in.Provider + "-" + slugify(in.Repo)
		if in.Repo == "" {
			in.Name = in.Provider + "-ci"
		}
	}
	if in.Role == "" {
		in.Role = "Developer"
	}

	body := map[string]any{
		"name": in.Name, "type": "machine", "role": in.Role,
		"project": resolved.Project, "environment": in.Environment,
	}
	if !in.StaticToken {
		trust, err := buildOIDCTrust(oidcTrustOptions{Provider: in.Provider, Issuer: in.Issuer, Repo: in.Repo, Branch: in.Branch})
		if err != nil {
			return err
		}
		body["oidc"] = trust
	}
	var result identityCreateResponse
	if err := c.Post(cmd.Context(), "/api/v1/orgs/"+url.PathEscape(resolved.Org)+"/identities", body, &result); err != nil {
		return err
	}
	workflow := ciWorkflow(in, resolved)
	if opts.JSON {
		return out.PrintJSON(map[string]any{"identity": result.Identity, "token": result.Token, "workflow": workflow})
	}
	out.Success("Created identity %s (%s, %s only).", result.Identity.Name, in.Role, in.Environment)
	if in.StaticToken {
		out.Info("Token (shown once): %s", result.Token)
		out.Warn("Copy it now and store it in your CI secret store as CLAVIS_TOKEN. It can't be shown again.")
		switch in.Provider {
		case "github":
			out.Info("GitHub: repository → Settings → Secrets and variables → Actions → New repository secret.")
		case "gitlab":
			out.Info("GitLab: project → Settings → CI/CD → Variables → Add variable (masked, protected).")
		}
	} else {
		out.Info("No secret to store: the identity trusts %s's own short-lived token for %s.", providerLabel(in.Provider), in.Repo)
	}
	out.Info("")
	out.Info("Add this to your pipeline (install the clavis CLI in an earlier step):")
	out.Info("")
	out.Info("%s", workflow)
	return nil
}

func providerLabel(provider string) string {
	if provider == "gitlab" {
		return "GitLab CI"
	}
	return "GitHub Actions"
}

var gitRemotePattern = regexp.MustCompile(`^(?:git@[^:]+:|https?://[^/]+/|ssh://git@[^/]+/)(.+?)(?:\.git)?/?$`)

// repoFromGitRemote reads owner/name (or the GitLab project path) from the
// origin remote of the current folder, or returns "" when it can't tell.
func repoFromGitRemote(provider string) string {
	raw, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return parseGitRemote(strings.TrimSpace(string(raw)), provider)
}

func parseGitRemote(remote, provider string) string {
	match := gitRemotePattern.FindStringSubmatch(remote)
	if match == nil {
		return ""
	}
	path := match[1]
	if provider == "github" && strings.Count(path, "/") != 1 {
		return ""
	}
	return path
}

// ciWorkflow renders the pipeline snippet for the chosen CI system and mode.
func ciWorkflow(in ciSetupOptions, resolved *resolvedContext) string {
	server, org, name := resolved.Server, resolved.Org, in.Name
	exchange := func(oidcVar string) string {
		return fmt.Sprintf(`curl -sS %s/api/v1/auth/oidc -H 'Content-Type: application/json' -d "{\"org\":\"%s\",\"identity\":\"%s\",\"token\":\"$%s\"}" | jq -r .token`, server, org, name, oidcVar)
	}
	envBlock := func(indent string) string {
		lines := []string{"CLAVIS_SERVER: " + server, "CLAVIS_ORG: " + org, "CLAVIS_PROJECT: " + resolved.Project, "CLAVIS_ENV: " + in.Environment}
		return indent + strings.Join(lines, "\n"+indent)
	}
	switch {
	case in.Provider == "github" && in.StaticToken:
		return "jobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n" +
			"      - run: clavis run -- npm test\n        env:\n          CLAVIS_TOKEN: ${{ secrets.CLAVIS_TOKEN }}\n" + envBlock("          ")
	case in.Provider == "github":
		return "permissions:\n  id-token: write\n  contents: read\njobs:\n  test:\n    runs-on: ubuntu-latest\n    steps:\n      - uses: actions/checkout@v4\n" +
			"      - name: Sign in to Clavis\n        run: |\n" +
			"          OIDC_TOKEN=$(curl -sS -H \"Authorization: Bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN\" \"$ACTIONS_ID_TOKEN_REQUEST_URL&audience=clavis\" | jq -r .value)\n" +
			"          TOKEN=$(" + exchange("OIDC_TOKEN") + ")\n" +
			"          echo \"::add-mask::$TOKEN\"\n          echo \"CLAVIS_TOKEN=$TOKEN\" >> \"$GITHUB_ENV\"\n" +
			"      - run: clavis run -- npm test\n        env:\n" + envBlock("          ")
	case in.StaticToken:
		return "test:\n  script:\n    - clavis run -- npm test\n  variables:\n" + envBlock("    ") +
			"\n  # CLAVIS_TOKEN comes from a masked, protected CI/CD variable.\n"
	default:
		return "test:\n  id_tokens:\n    CLAVIS_OIDC_TOKEN:\n      aud: clavis\n  script:\n" +
			"    - export CLAVIS_TOKEN=$(" + exchange("CLAVIS_OIDC_TOKEN") + ")\n" +
			"    - clavis run -- npm test\n  variables:\n" + envBlock("    ")
	}
}

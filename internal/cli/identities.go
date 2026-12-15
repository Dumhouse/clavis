package cli

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

type identityJSON struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Role            string   `json:"role"`
	ProjectID       string   `json:"project_id,omitempty"`
	Environment     string   `json:"environment,omitempty"`
	OIDCIssuer      string   `json:"oidc_issuer,omitempty"`
	OIDCAudience    string   `json:"oidc_audience,omitempty"`
	AllowedCommands []string `json:"allowed_commands,omitempty"`
}

type identitiesResponse struct {
	Identities []identityJSON `json:"identities"`
}

type identityCreateResponse struct {
	Identity identityJSON `json:"identity"`
	Token    string       `json:"token"`
}

func newIdentitiesCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "identities",
		Short: "Manage machine and workload identities",
	}
	cmd.AddCommand(newIdentitiesListCommand(opts))
	cmd.AddCommand(newIdentitiesCreateCommand(opts))
	cmd.AddCommand(newIdentitiesRevokeCommand(opts))
	return cmd
}

func newIdentitiesListCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List identities",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := opts.output()
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			if resolved.Org == "" {
				return fmt.Errorf("no organization: pass --org or run `clavis init`")
			}
			c, err := resolved.newClient()
			if err != nil {
				return err
			}
			var result identitiesResponse
			if err := c.Get(cmd.Context(), "/api/v1/orgs/"+url.PathEscape(resolved.Org)+"/identities", &result); err != nil {
				return err
			}
			if opts.JSON {
				return out.PrintJSON(result.Identities)
			}
			rows := make([][]string, 0, len(result.Identities))
			for _, identity := range result.Identities {
				rows = append(rows, []string{identity.Name, identity.Type, identity.Role, identity.Environment, identity.OIDCIssuer})
			}
			out.Table([]string{"NAME", "TYPE", "ROLE", "ENV", "OIDC ISSUER"}, rows)
			return nil
		},
	}
}

func newIdentitiesCreateCommand(opts *Options) *cobra.Command {
	var (
		identityType      string
		role              string
		oidc              string
		issuer            string
		audience          string
		repo              string
		branch            string
		ghEnvironment     string
		k8sNamespace      string
		k8sServiceAccount string
		gcpServiceAccount string
		awsAccount        string
		awsARN            string
		awsUserID         string
		claims            []string
		project           string
		environment       string
		expiresInDays     int
	)
	cmd := &cobra.Command{
		Use:   "create [NAME]",
		Short: "Create a machine or workload identity and its first token",
		Long: "Create a non-human identity, such as a deploy server or CI job, and print its token once.\n\n" +
			"In a terminal, anything you leave out (name, role, project, environment) is asked\n" +
			"as a question. In scripts, pass every option as a flag; nothing is asked.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := opts.output()
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			if resolved.Org == "" {
				return fmt.Errorf("no organization: pass --org or run `clavis setup`")
			}
			c, err := resolved.newClient()
			if err != nil {
				return err
			}
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			guided := interactiveTerminal() && !opts.JSON && identityType == "machine"
			if name == "" && !guided {
				return fmt.Errorf("pass a name for the identity, for example: clavis identities create deploy-bot --role Developer")
			}
			if guided {
				answers, err := askIdentityOptions(cmd, c, resolved, identityAnswers{
					Name: name, Role: role, Project: project, Environment: environment,
				})
				if err != nil {
					return err
				}
				name, role, project, environment = answers.Name, answers.Role, answers.Project, answers.Environment
			}
			body := map[string]any{
				"name": name, "type": identityType, "role": role,
				"project": project, "environment": environment,
			}
			if expiresInDays > 0 {
				body["expires_in_days"] = expiresInDays
			}
			trust, err := buildOIDCTrust(oidcTrustOptions{
				Provider: oidc, Issuer: issuer, Audience: audience, Repo: repo,
				Branch: branch, Environment: ghEnvironment,
				K8sNamespace: k8sNamespace, K8sServiceAccount: k8sServiceAccount,
				GCPServiceAccount: gcpServiceAccount, Claims: claims,
			})
			if err != nil {
				return err
			}
			if trust != nil {
				body["oidc"] = trust
			}
			if awsAccount != "" || awsARN != "" || awsUserID != "" {
				body["aws"] = map[string]string{
					"account": awsAccount, "arn_pattern": awsARN, "user_id_pattern": awsUserID,
				}
			}
			var result identityCreateResponse
			endpoint := "/api/v1/orgs/" + url.PathEscape(resolved.Org) + "/identities"
			if err := c.Post(cmd.Context(), endpoint, body, &result); err != nil {
				return err
			}
			if opts.JSON {
				return out.PrintJSON(result)
			}
			out.Success("Created identity %s.", result.Identity.Name)
			out.Info("Role: %s   Project: %s   Environment: %s",
				firstNonEmpty(result.Identity.Role, "Developer"),
				firstNonEmpty(project, "all projects"),
				firstNonEmpty(environment, "all environments"))
			if result.Token != "" {
				out.Info("Token (shown once): %s", result.Token)
				out.Info("")
				out.Warn("Copy the token now. Clavis can't show it again; if you lose it, create a new one.")
				out.Info("Use it on the machine that runs your app:")
				out.Info("  CLAVIS_TOKEN=<token> clavis run -- <your command>")
				out.Info("It expires after 90 days unless you set --expires-in-days. Revoke it with: clavis identities revoke %s", result.Identity.Name)
			} else {
				out.Info("No token was issued: this identity signs in through its OIDC or AWS trust, so your pipeline needs no stored secret.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&identityType, "type", "machine", "machine or agent")
	cmd.Flags().StringVar(&role, "role", "", "what the identity may do: Viewer, Developer, Admin, Owner or a custom role (default Developer; agents always get read-names + use)")
	cmd.Flags().StringVar(&oidc, "oidc", "", "oidc provider preset: github, gitlab, kubernetes, gcp, or generic")
	cmd.Flags().StringVar(&issuer, "issuer", "", "OIDC issuer URL")
	cmd.Flags().StringVar(&audience, "audience", "", "OIDC audience (default clavis for GitHub/GitLab)")
	cmd.Flags().StringVar(&repo, "repo", "", "repository claim (GitHub owner/name or GitLab project path)")
	cmd.Flags().StringVar(&branch, "branch", "", "branch claim")
	cmd.Flags().StringVar(&ghEnvironment, "gh-environment", "", "GitHub environment claim")
	cmd.Flags().StringVar(&k8sNamespace, "k8s-namespace", "", "Kubernetes namespace for service account auth")
	cmd.Flags().StringVar(&k8sServiceAccount, "k8s-service-account", "", "Kubernetes service account name")
	cmd.Flags().StringVar(&gcpServiceAccount, "gcp-service-account", "", "GCP service account email claim")
	cmd.Flags().StringVar(&awsAccount, "aws-account", "", "AWS account ID for SigV4 trust")
	cmd.Flags().StringVar(&awsARN, "aws-arn", "", "AWS ARN glob for SigV4 trust")
	cmd.Flags().StringVar(&awsUserID, "aws-user-id", "", "AWS user ID glob for SigV4 trust")
	cmd.Flags().StringArrayVar(&claims, "claim", nil, "additional OIDC claim condition key=value")
	cmd.Flags().StringVar(&project, "project", "", "limit the identity to one project (slug); default: all projects")
	cmd.Flags().StringVar(&environment, "only-env", "", "limit the identity to environments matching this name or glob, such as prod or staging-*; default: all")
	cmd.Flags().StringVar(&environment, "identity-env", "", "same as --only-env (older name, still works)")
	cmd.Flags().IntVar(&expiresInDays, "expires-in-days", 0, "token lifetime in days (default 90; agents default to 1 day, max 7)")
	return cmd
}

func newIdentitiesRevokeCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke NAME",
		Short: "Revoke an identity and its tokens",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := opts.output()
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			if resolved.Org == "" {
				return fmt.Errorf("no organization: pass --org or run `clavis init`")
			}
			c, err := resolved.newClient()
			if err != nil {
				return err
			}
			var result identitiesResponse
			if err := c.Get(cmd.Context(), "/api/v1/orgs/"+url.PathEscape(resolved.Org)+"/identities", &result); err != nil {
				return err
			}
			var id string
			for _, identity := range result.Identities {
				if strings.EqualFold(identity.Name, args[0]) {
					id = identity.ID
					break
				}
			}
			if id == "" {
				return fmt.Errorf("identity %q not found", args[0])
			}
			if err := c.Delete(cmd.Context(), "/api/v1/orgs/"+url.PathEscape(resolved.Org)+"/identities/"+url.PathEscape(id)); err != nil {
				return err
			}
			out.Success("Revoked identity %s.", args[0])
			return nil
		},
	}
}

type oidcTrustOptions struct {
	Provider          string
	Issuer            string
	Audience          string
	Repo              string
	Branch            string
	Environment       string
	K8sNamespace      string
	K8sServiceAccount string
	GCPServiceAccount string
	Claims            []string
}

func buildOIDCTrust(in oidcTrustOptions) (map[string]any, error) {
	if in.Provider == "" {
		return nil, nil
	}
	trust := map[string]any{}
	claimMap := map[string]string{}
	switch in.Provider {
	case "github":
		if in.Issuer == "" {
			in.Issuer = "https://token.actions.githubusercontent.com"
		}
		if in.Audience == "" {
			in.Audience = "clavis"
		}
		if in.Repo != "" {
			claimMap["repository"] = in.Repo
		}
		if in.Branch != "" {
			claimMap["ref"] = normalizeRef(in.Branch)
		}
		if in.Environment != "" {
			claimMap["environment"] = in.Environment
		}
	case "gitlab":
		if in.Issuer == "" {
			in.Issuer = "https://gitlab.com"
		}
		if in.Audience == "" {
			in.Audience = "clavis"
		}
		if in.Repo != "" {
			claimMap["project_path"] = in.Repo
		}
		if in.Branch != "" {
			claimMap["ref"] = normalizeRef(in.Branch)
		}
		if in.Environment != "" {
			claimMap["environment"] = in.Environment
		}
	case "kubernetes":
		if in.Audience == "" {
			in.Audience = "clavis"
		}
		if in.Issuer == "" {
			return nil, fmt.Errorf("--issuer is required for Kubernetes service account auth")
		}
		if (in.K8sNamespace == "") != (in.K8sServiceAccount == "") {
			return nil, fmt.Errorf("--k8s-namespace and --k8s-service-account must be used together")
		}
		if in.K8sNamespace != "" {
			claimMap["sub"] = "system:serviceaccount:" + in.K8sNamespace + ":" + in.K8sServiceAccount
		}
	case "gcp":
		if in.Issuer == "" {
			in.Issuer = "https://accounts.google.com"
		}
		if in.Audience == "" {
			in.Audience = "clavis"
		}
		if in.GCPServiceAccount != "" {
			claimMap["email"] = in.GCPServiceAccount
		}
	case "generic":
	default:
		return nil, fmt.Errorf("--oidc must be github, gitlab, kubernetes, gcp, or generic")
	}
	for _, claim := range in.Claims {
		parts := strings.SplitN(claim, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid --claim %q (want key=value)", claim)
		}
		claimMap[parts[0]] = parts[1]
	}
	if len(claimMap) > 0 {
		trust["claims"] = claimMap
	}
	trust["issuer"] = in.Issuer
	trust["audience"] = in.Audience
	return trust, nil
}

func normalizeRef(branch string) string {
	if strings.HasPrefix(branch, "refs/") {
		return branch
	}
	return "refs/heads/" + branch
}

type identityAnswers struct {
	Name        string
	Role        string
	Project     string
	Environment string
}

// askIdentityOptions asks, in plain words, for whatever the flags left out.
// Flags that were passed are never asked about again.
func askIdentityOptions(cmd *cobra.Command, c apiClient, resolved *resolvedContext, in identityAnswers) (identityAnswers, error) {
	ctx := cmd.Context()
	flags := cmd.Flags()
	var err error
	if in.Name == "" {
		in.Name, err = promptLine("Name for this identity (for example deploy-server or github-ci): ")
		if err != nil {
			return in, err
		}
		if in.Name == "" {
			return in, fmt.Errorf("a name is required")
		}
	}
	if !flags.Changed("role") {
		roles := []string{"Developer", "Viewer", "Admin", "Owner"}
		var list struct {
			Roles []struct {
				Name    string `json:"name"`
				Builtin bool   `json:"builtin"`
			} `json:"roles"`
		}
		// Listing roles needs a permission; fall back to the built-in ones.
		if c.Get(ctx, "/api/v1/orgs/"+url.PathEscape(resolved.Org)+"/roles", &list) == nil {
			for _, role := range list.Roles {
				if !role.Builtin {
					roles = append(roles, role.Name)
				}
			}
		}
		labels := make([]string, len(roles))
		for i, role := range roles {
			labels[i] = role + identityRoleHint(role)
		}
		index, err := promptChoice("What may it do?", labels, 0)
		if err != nil {
			return in, err
		}
		in.Role = roles[index]
	}
	if !flags.Changed("project") {
		var list struct {
			Projects []struct {
				Slug string `json:"slug"`
				Name string `json:"name"`
			} `json:"projects"`
		}
		if err := c.Get(ctx, "/api/v1/orgs/"+url.PathEscape(resolved.Org)+"/projects", &list); err == nil && len(list.Projects) > 0 {
			labels := []string{"All projects in " + resolved.Org}
			defaultIdx := 0
			for i, project := range list.Projects {
				labels = append(labels, fmt.Sprintf("%s (%s)", project.Name, project.Slug))
				if project.Slug == resolved.Project {
					defaultIdx = i + 1
				}
			}
			index, err := promptChoice("Which project can it use?", labels, defaultIdx)
			if err != nil {
				return in, err
			}
			if index > 0 {
				in.Project = list.Projects[index-1].Slug
			}
		}
	}
	if !flags.Changed("identity-env") && !flags.Changed("only-env") && in.Project != "" {
		var detail struct {
			Environments []struct {
				Slug string `json:"slug"`
				Type string `json:"type"`
			} `json:"environments"`
		}
		path := "/api/v1/orgs/" + url.PathEscape(resolved.Org) + "/projects/" + url.PathEscape(in.Project)
		if err := c.Get(ctx, path, &detail); err == nil && len(detail.Environments) > 0 {
			labels := []string{"All environments"}
			for _, env := range detail.Environments {
				labels = append(labels, fmt.Sprintf("%s only (%s)", env.Slug, env.Type))
			}
			index, err := promptChoice("Which environment can it use?", labels, 0)
			if err != nil {
				return in, err
			}
			if index > 0 {
				in.Environment = detail.Environments[index-1].Slug
			}
		}
	}
	return in, nil
}

func identityRoleHint(role string) string {
	switch role {
	case "Developer":
		return " - read and write secrets (usual choice for deploys and CI)"
	case "Viewer":
		return " - read only"
	case "Admin":
		return " - manage projects, members and tokens"
	case "Owner":
		return " - full control of the organization"
	}
	return " - custom role"
}

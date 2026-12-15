package cli

import (
	"errors"

	"github.com/spf13/cobra"
)

func newOrgsCommand(opts *Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "orgs",
		Short: "List and create organizations",
	}
	cmd.AddCommand(newOrgsListCommand(opts))
	cmd.AddCommand(newOrgsCreateCommand(opts))
	return cmd
}

type orgJSON struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

func newOrgsListCommand(opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List the organizations you belong to",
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
			var result struct {
				Orgs []orgJSON `json:"orgs"`
			}
			if err := c.Get(cmd.Context(), "/api/v1/orgs", &result); err != nil {
				return err
			}
			if opts.JSON {
				return out.PrintJSON(result.Orgs)
			}
			if len(result.Orgs) == 0 {
				out.Info("You are not in an organization yet. Create one with: clavis orgs create NAME")
				return nil
			}
			rows := make([][]string, 0, len(result.Orgs))
			for _, org := range result.Orgs {
				rows = append(rows, []string{org.Slug, org.Name, org.Role})
			}
			out.Table([]string{"ORG", "NAME", "ROLE"}, rows)
			return nil
		},
	}
}

func newOrgsCreateCommand(opts *Options) *cobra.Command {
	var slug string
	cmd := &cobra.Command{
		Use:   "create [NAME]",
		Short: "Create an organization and become its owner",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := opts.output()
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			c, err := resolved.newClient()
			if err != nil {
				return err
			}
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			if name == "" {
				if !interactiveTerminal() || opts.JSON {
					return errors.New("pass a name for the organization, for example: clavis orgs create \"Acme Inc\"")
				}
				name, err = promptLine("Organization name: ")
				if err != nil {
					return err
				}
			}
			if name == "" {
				return errors.New("organization name is required")
			}
			if slug == "" {
				slug = slugify(name)
			}
			var created orgJSON
			if err := c.Post(cmd.Context(), "/api/v1/orgs", map[string]string{"name": name, "slug": slug}, &created); err != nil {
				return err
			}
			if opts.JSON {
				return out.PrintJSON(created)
			}
			out.Success("Created organization %s (%s)", created.Name, created.Slug)
			out.Info("Next: add a project with `clavis setup` in your project folder.")
			return nil
		},
	}
	cmd.Flags().StringVar(&slug, "slug", "", "short name used in URLs and commands (default: made from the name)")
	return cmd
}

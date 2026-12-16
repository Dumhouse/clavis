package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/dumhouse/clavis/internal/authn"
	"github.com/dumhouse/clavis/internal/config"
)

func newSetupTokenCommand(_ *Options) *cobra.Command {
	var configPath string
	var showURL bool
	cmd := &cobra.Command{
		Use:   "setup-token",
		Short: "Print the one-time first-run setup token",
		Long: `Print the one-time token that claims a fresh server.

To open owner setup in your browser, print the full link:

  clavis setup-token --url

Run it from the server's working directory with the same configuration. In Docker:

  docker exec clavis clavis setup-token --url

The token file is deleted once the owner account exists.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return err
			}
			path := filepath.Join(filepath.Dir(cfg.Database.Path), "setup-token")
			raw, err := os.ReadFile(path) //nolint:gosec // G304: path derives from the operator's own configuration
			if errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("no setup token at %s. Open %s to check whether an owner account already exists. If setup is still required, run this command from the server's working directory with the same configuration", path, strings.TrimRight(cfg.Server.BaseURL, "/"))
			}
			if err != nil {
				return fmt.Errorf("read setup token: %w", err)
			}
			result := strings.TrimSpace(string(raw))
			if result == "" {
				return fmt.Errorf("setup token file at %s is empty", path)
			}
			if showURL {
				linkToken := result
				if cfg.Server.Setup.Token != "" {
					// An operator-set token is a secret they already know; keep it out of the link.
					linkToken = ""
				}
				result = authn.SetupURL(cfg.Server.BaseURL, linkToken)
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), result)
			return err
		},
	}
	cmd.Flags().StringVarP(&configPath, "config", "c", "", "path to clavis.yaml")
	cmd.Flags().BoolVar(&showURL, "url", false, "print the browser setup link with the token filled in")
	return cmd
}

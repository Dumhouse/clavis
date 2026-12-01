package cli

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dumhouse/clavis/internal/backup"
	"github.com/dumhouse/clavis/internal/service"
	"github.com/dumhouse/clavis/internal/version"
	"github.com/dumhouse/clavis/pkg/client"
)

func newPortableBackupCommand(opts *Options) *cobra.Command {
	var all bool
	var out, keyFile string
	cmd := &cobra.Command{
		Use: "backup", Short: "Save an encrypted archive of project secrets", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if out == "" {
				return fmt.Errorf("pass --out FILE")
			}
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			org, project := resolved.Org, resolved.Project
			if all {
				if opts.Org != "" || opts.Project != "" {
					return fmt.Errorf("use --all by itself or select a project with --org and --project")
				}
				org, project = "", ""
			} else if org == "" || project == "" {
				return fmt.Errorf("select a project with --org and --project, or pass --all")
			}
			c, err := portableClient(resolved)
			if err != nil {
				return err
			}
			key, err := readRecoveryKey(keyFile)
			if err != nil {
				return err
			}
			var result struct{ Archive []byte }
			if err := c.Post(cmd.Context(), "/api/v1/backups/portable", map[string]string{
				"org": org, "project": project, "recovery_key": key,
			}, &result); err != nil {
				return err
			}
			if err := writeNewPrivateFile(out, result.Archive); err != nil {
				return err
			}
			opts.output().Success("Wrote encrypted project archive to %s.", out)
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "include all projects and environments you can back up")
	cmd.Flags().StringVarP(&out, "out", "o", "", "archive file to create")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "read the recovery key from a file instead of prompting")
	var keyOut string
	gen := &cobra.Command{
		Use: "keygen", Short: "Generate a random recovery key", Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if keyOut == "" {
				return fmt.Errorf("pass --out FILE")
			}
			var key [32]byte
			if _, err := rand.Read(key[:]); err != nil {
				return err
			}
			defer clear(key[:])
			return writeNewPrivateFile(keyOut, []byte(hex.EncodeToString(key[:])+"\n"))
		},
	}
	gen.Flags().StringVarP(&keyOut, "out", "o", "", "private recovery key file to create")
	cmd.AddCommand(gen)
	return cmd
}

func newPortableRestoreCommand(opts *Options) *cobra.Command {
	var yes, onlyProject bool
	var keyFile string
	cmd := &cobra.Command{
		Use: "restore FILE", Short: "Preview or restore an encrypted project archive", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resolved, err := opts.resolveContext(false)
			if err != nil {
				return err
			}
			c, err := portableClient(resolved)
			if err != nil {
				return err
			}
			file, err := os.Open(args[0]) //nolint:gosec // Operator selects the archive.
			if err != nil {
				return err
			}
			defer func() { _ = file.Close() }()
			archive, err := io.ReadAll(io.LimitReader(file, backup.MaxPortableSize+1))
			if err != nil {
				return err
			}
			if len(archive) > backup.MaxPortableSize {
				return fmt.Errorf("portable archive is too large")
			}
			key, err := readRecoveryKey(keyFile)
			if err != nil {
				return err
			}
			org, project := "", ""
			if onlyProject {
				org, project = resolved.Org, resolved.Project
				if org == "" || project == "" {
					return fmt.Errorf("select --org and --project for a single-project restore")
				}
			}
			var result struct {
				Projects []service.PortableRestoreTarget
				Failed   bool
			}
			if err := c.Post(cmd.Context(), "/api/v1/backups/restore", map[string]any{
				"archive": archive, "recovery_key": key, "confirm": yes, "org": org, "project": project,
			}, &result); err != nil {
				return err
			}
			out := opts.output()
			if opts.JSON {
				if err := out.PrintJSON(result.Projects); err != nil {
					return err
				}
			} else {
				for _, project := range result.Projects {
					verb := "Preview"
					if yes {
						verb = "Pending"
						if project.Applied {
							verb = "Restored"
						}
					}
					out.Info("%s %s/%s: %d secrets", verb, project.Org, project.Project, project.Count)
				}
				if !yes {
					out.Info("Run with --yes to write new versions without deleting unlisted secrets.")
				}
			}
			if result.Failed {
				return fmt.Errorf("restore stopped before all projects completed")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "apply the restore instead of previewing")
	cmd.Flags().BoolVar(&onlyProject, "only-project", false, "restore only the selected organization and project")
	cmd.Flags().StringVar(&keyFile, "key-file", "", "read the recovery key from a file instead of prompting")
	return cmd
}

func portableClient(resolved *resolvedContext) (*client.Client, error) {
	if resolved.Token == "" {
		return nil, resolved.notLoggedIn()
	}
	u, err := url.Parse(resolved.Server)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || ip.IsLoopback())) {
		return nil, fmt.Errorf("portable backup requires HTTPS or a local loopback server")
	}
	hc, err := httpClientFor(resolved.Server, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return client.New(resolved.Server, client.WithToken(resolved.Token), client.WithHTTPClient(hc),
		client.WithUserAgent("clavis-cli/"+version.Version), client.WithResponseLimit(backup.MaxPortableSize*4/3+4096))
}

func readRecoveryKey(path string) (string, error) {
	if path == "" {
		return promptSecret("Recovery key: ")
	}
	file, err := os.Open(path) //nolint:gosec // Operator selects the key file.
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, 128))
	defer clear(data)
	return strings.TrimSpace(string(data)), err
}

func writeNewPrivateFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // Operator selects the output file.
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

var errSetupCanceled = errors.New("setup canceled")

func newSetupCommand(opts *Options) *cobra.Command {
	var projectName string
	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Guided setup: sign in, pick or create a project, add secrets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !interactiveTerminal() {
				return errors.New("`clavis setup` asks questions, so it needs a terminal. In scripts use `clavis login`, `clavis init` and `clavis import`")
			}
			return runSetup(cmd, opts, projectName)
		},
	}
	cmd.Flags().StringVar(&projectName, "project-name", "", "name for a new project, skipping the question")
	return cmd
}

// runSetup walks a new user from a fresh install to a linked folder with
// secrets. Every step skips itself when it is already done.
func runSetup(cmd *cobra.Command, opts *Options, projectName string) error {
	out := opts.output()
	out.Info("Let's get this folder set up. Press Ctrl+C at any time to stop.")
	out.Info("")
	out.Info("Step 1 of 4: connect to Clavis and sign in")
	if err := ensureSignedIn(cmd, opts); err != nil {
		if errors.Is(err, errSetupCanceled) {
			out.Info("Setup paused. Run clavis setup again when you're ready.")
			return nil
		}
		return err
	}
	return setupAfterSignIn(cmd, opts, projectName)
}

// setupAfterSignIn runs the steps that need a signed-in user.
func setupAfterSignIn(cmd *cobra.Command, opts *Options, projectName string) error {
	out := opts.output()
	out.Info("")
	out.Info("Step 2 of 4: choose where secrets live")
	linked, err := linkProject(cmd, opts, projectName, true)
	if err != nil {
		return err
	}
	out.Success("Linked this folder to %s/%s (%s)", linked.Org, linked.Project, linked.Env)
	out.Info("")
	out.Info("Step 3 of 4: add secrets")
	if err := setupSecrets(cmd.Context(), opts, linked); err != nil {
		out.Warn("Skipped secrets: %v", err)
	}
	out.Info("")
	out.Info("Step 4 of 4: stop secrets leaking into git")
	setupHook(opts)
	out.Info("")
	out.Success("All set.")
	if cfg, _, loadErr := loadProjectConfig("."); loadErr == nil && cfg != nil && cfg.Run != "" {
		out.Info("Start your app with its secrets: clavis run   (runs %s)", cfg.Run)
	} else {
		out.Info("Start your app with its secrets: clavis run <your command>")
	}
	out.Info("Check anything with: clavis doctor")
	return nil
}

// ensureSignedIn makes sure the saved server answers and the token works,
// signing in when needed. When the server cannot be reached it explains why and
// offers to try another address.
func ensureSignedIn(cmd *cobra.Command, opts *Options) error {
	out := opts.output()
	askedServer := false
	for {
		resolved, err := opts.resolveContext(false)
		if err != nil {
			return err
		}
		if resolved.ServerFrom == defaultServerSource && !askedServer {
			askedServer = true
			opts.ServerURL, err = chooseSetupServer(out)
			if err != nil {
				return err
			}
			continue
		}
		var failure error
		if resolved.Token == "" {
			out.Info("Not signed in to %s.", resolved.Server)
			failure = runLogin(cmd, opts, true)
		} else if c, clientErr := resolved.newClient(); clientErr != nil {
			failure = clientErr
		} else {
			var me whoAmIResponse
			failure = c.Get(cmd.Context(), "/api/v1/auth/me", &me)
			if failure == nil {
				out.Success("Signed in to %s as %s", resolved.Server, firstNonEmpty(me.User.Name, me.User.Email))
				return nil
			}
			if friendlyNetworkError(failure) == "" {
				out.Warn("Your saved sign-in no longer works. Signing in again.")
				failure = runLogin(cmd, opts, true)
			}
		}
		if failure == nil {
			return nil
		}
		message := friendlyNetworkError(failure)
		retry := "Try this server again"
		var ownerSetup *ownerSetupRequired
		if errors.As(failure, &ownerSetup) {
			message = ownerSetup.Error()
			retry = "I created the owner account. Continue to sign in"
		}
		var wrongServer *deviceLoginUnavailable
		if errors.As(failure, &wrongServer) {
			message = wrongServer.Error()
		}
		if message == "" {
			return failure
		}
		out.Hint("%s", message)
		choice, err := promptChoice("What would you like to do?", []string{
			retry, "Connect to a different Clavis server", "Exit setup",
		}, 0)
		if err != nil {
			return promptFailure(err)
		}
		if choice == 2 {
			return errSetupCanceled
		}
		if choice == 1 {
			address, err := promptSetupServerURL(out)
			if err != nil {
				return err
			}
			if address != "" {
				opts.ServerURL = address
			}
		}
	}
}

// promptFailure treats end of input as the user leaving setup and returns any
// other read error as is.
func promptFailure(err error) error {
	if errors.Is(err, io.EOF) {
		return errSetupCanceled
	}
	return err
}

func chooseSetupServer(out *Output) (string, error) {
	out.Info("Joining a team? Ask the person who invited you or your administrator for your team's Clavis sign-in URL.")
	out.Info("If you have an invitation, open it in your browser and use the address of the Clavis site it takes you to.")
	out.Info("If you don't have an instance yet and want to run your own, choose a server on this computer.")
	for {
		choice, err := promptChoice("Where is your Clavis server?", []string{
			"Connect to an existing Clavis server", "Use a server on this computer", "Exit setup",
		}, 0)
		if err != nil {
			return "", promptFailure(err)
		}
		if choice == 2 {
			return "", errSetupCanceled
		}
		if choice == 1 {
			return defaultServer, nil
		}
		address, err := promptSetupServerURL(out)
		if err != nil || address != "" {
			return address, err
		}
	}
}

func promptSetupServerURL(out *Output) (string, error) {
	for {
		address, err := promptLine("Paste the address of your team's Clavis sign-in page (Enter to go back): ")
		if err != nil {
			return "", promptFailure(err)
		}
		if address == "" {
			return "", nil
		}
		if !strings.Contains(address, "://") {
			address = "https://" + address
		}
		if u, err := url.Parse(address); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil {
			return u.Scheme + "://" + u.Host, nil
		}
		out.Hint("Enter a complete HTTP or HTTPS server URL, including your team's hostname. Ask your Clavis administrator if you're unsure.")
	}
}

// dotenvCandidates lists real env files in the current folder, leaving out
// templates such as .env.example that hold placeholders.
func dotenvCandidates(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var found []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (name != ".env" && !strings.HasPrefix(name, ".env.")) {
			continue
		}
		switch {
		case strings.HasSuffix(name, ".example"), strings.HasSuffix(name, ".sample"), strings.HasSuffix(name, ".template"), strings.HasSuffix(name, ".dist"):
			continue
		}
		found = append(found, filepath.Join(dir, name))
	}
	sort.Strings(found)
	return found
}

func setupSecrets(ctx context.Context, opts *Options, resolved *resolvedContext) error {
	out := opts.output()
	c, err := resolved.newClient()
	if err != nil {
		return err
	}
	where := fmt.Sprintf("%s/%s/%s", resolved.Org, resolved.Project, resolved.Env)
	files := dotenvCandidates(".")
	for {
		labels := make([]string, 0, len(files)+2)
		for _, file := range files {
			labels = append(labels, "Import "+filepath.Base(file))
		}
		labels = append(labels, "Type a secret in", "Skip for now")
		choice, err := promptChoice("Add secrets to "+where+":", labels, len(labels)-1)
		if err != nil {
			return err
		}
		switch {
		case choice < len(files):
			entries, err := collectImportEntries(files[choice], "")
			if err != nil {
				out.Warn("%v", err)
				continue
			}
			imported := 0
			for _, entry := range entries {
				if _, _, err := upsertSecret(ctx, c, resolved, entry.key, entry.value, entry.kind, "", "Imported from "+entry.source, entry.folder); err != nil {
					return fmt.Errorf("import %s: %w", entry.key, err)
				}
				imported++
			}
			out.Success("Imported %d keys from %s", imported, filepath.Base(files[choice]))
			files = append(files[:choice], files[choice+1:]...)
		case choice == len(files):
			key, err := promptLine("Secret name (for example DATABASE_URL): ")
			if err != nil || key == "" {
				continue
			}
			value, err := promptSecret("Value (hidden): ")
			if err != nil {
				return err
			}
			if _, _, err := upsertSecret(ctx, c, resolved, key, value, "secret", "", "Added by clavis setup", ""); err != nil {
				out.Warn("Could not save %s: %v", key, err)
				continue
			}
			out.Success("Saved %s", key)
		default:
			return nil
		}
		more, err := confirmDefaultYes("Add more?")
		if err != nil || !more {
			return err
		}
	}
}

func setupHook(opts *Options) {
	out := opts.output()
	if _, err := os.Stat(".git"); err != nil {
		out.Info("Not a git repository, so no commit hook is needed.")
		return
	}
	out.Info("Clavis can check your files each time you run `git commit`. If a file holds a")
	out.Info("Clavis token or one of your stored secret values, the commit is stopped and")
	out.Info("you see where it is, so a secret never ends up in git history.")
	out.Info("It only runs on this computer. Skip one check with `git commit --no-verify`.")
	out.Info("Recommended: say yes if you commit this project to git (or push it to GitHub, GitLab or similar).")
	install, err := confirmDefaultYes("Install this check (a git pre-commit hook)?")
	if err != nil || !install {
		return
	}
	if err := installScanHook(); err != nil {
		out.Warn("%v", err)
		return
	}
	out.Success("Installed. Remove it any time by deleting .git/hooks/pre-commit")
}

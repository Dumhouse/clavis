package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// notLoggedInError is returned when a command needs a sign-in the computer
// does not have.
type notLoggedInError struct {
	msg    string
	Server string
}

func (e *notLoggedInError) Error() string { return e.msg }

// noRecoveryCommands never prompt: they are not about a project, they run
// unattended, or they speak a protocol on stdin/stdout.
var noRecoveryCommands = map[string]bool{
	"login": true, "logout": true, "setup": true, "init": true, "unlink": true,
	"setup-token": true, "server": true, "healthcheck": true, "doctor": true,
	"help": true, "version": true, "mcp": true, "prompt": true, "upgrade": true,
	"update": true, "completion": true, "trust": true, "admin": true,
}

func isNoProjectContext(err error) bool {
	return strings.HasPrefix(err.Error(), "no project context")
}

// offerRecovery asks to fix a missing sign-in or project link and returns true
// when it was fixed, so the caller can run the original command again. It does
// nothing in scripts, with --json, or when CLAVIS_TOKEN is set (a token that
// was supplied is not something to sign in over).
func offerRecovery(err error, top string, opts *Options) bool {
	if top == "" || noRecoveryCommands[top] || opts.JSON || !isInteractive() {
		return false
	}
	var notLoggedIn *notLoggedInError
	switch {
	case errors.As(err, &notLoggedIn):
		if os.Getenv("CLAVIS_TOKEN") != "" {
			return false
		}
		fmt.Fprintf(os.Stderr, "You are not signed in to %s.\n", notLoggedIn.Server)
		ok, askErr := confirmDefaultYes("Sign in now?")
		if askErr != nil || !ok {
			fmt.Fprintln(os.Stderr, "Sign in later with: clavis login")
			return false
		}
		args := []string{"login"}
		if opts.ServerURL != "" {
			args = append(args, "--server", opts.ServerURL)
		}
		return execute(args, false) == ExitOK
	case isNoProjectContext(err):
		fmt.Fprintln(os.Stderr, "This folder is not linked to a project yet.")
		ok, askErr := confirmDefaultYes("Set it up now?")
		if askErr != nil || !ok {
			fmt.Fprintln(os.Stderr, "Set it up later with: clavis setup")
			return false
		}
		args := []string{"setup"}
		if opts.ServerURL != "" {
			args = append(args, "--server", opts.ServerURL)
		}
		return execute(args, false) == ExitOK
	}
	return false
}

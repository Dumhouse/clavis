package cli

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

func withTerminal(t *testing.T, input string) {
	t.Helper()
	oldIn, oldInteractive := stdin, isInteractive
	stdin, isInteractive = bufio.NewReader(strings.NewReader(input)), func() bool { return true }
	t.Cleanup(func() { stdin, isInteractive = oldIn, oldInteractive })
}

func TestOfferRecoveryOnlyForFixableErrorsAtATerminal(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "")
	notLoggedIn := &notLoggedInError{msg: "not logged in to https://x", Server: "https://x"}
	noProject := errors.New("no project context: run `clavis init`")

	// A person says no: nothing is run.
	withTerminal(t, "n\nn\n")
	if offerRecovery(notLoggedIn, "secrets", &Options{}) || offerRecovery(noProject, "run", &Options{}) {
		t.Fatal("declined recovery must report false")
	}
	// Never for commands that must not prompt, JSON output or unrelated errors.
	withTerminal(t, "y\n")
	if offerRecovery(notLoggedIn, "mcp", &Options{}) {
		t.Error("mcp must never prompt")
	}
	if offerRecovery(notLoggedIn, "secrets", &Options{JSON: true}) {
		t.Error("--json must never prompt")
	}
	if offerRecovery(errors.New("boom"), "secrets", &Options{}) {
		t.Error("unrelated errors must not offer recovery")
	}
	t.Setenv("CLAVIS_TOKEN", "abc")
	if offerRecovery(notLoggedIn, "secrets", &Options{}) {
		t.Error("an explicit CLAVIS_TOKEN must not offer sign-in")
	}
	// Without a terminal (scripts, pipes) it never asks.
	isInteractive = func() bool { return false }
	t.Setenv("CLAVIS_TOKEN", "")
	if offerRecovery(notLoggedIn, "secrets", &Options{}) {
		t.Error("no terminal must not prompt")
	}
}

func TestNotLoggedInErrorKeepsItsMessage(t *testing.T) {
	t.Setenv("CLAVIS_TOKEN", "")
	t.Setenv("CLAVIS_CREDENTIAL_FILE", t.TempDir()+"/creds")
	r := &resolvedContext{Server: "https://x", ServerFrom: "--server"}
	err := r.notLoggedIn()
	var typed *notLoggedInError
	if !errors.As(err, &typed) || !strings.Contains(err.Error(), "not logged in to https://x") {
		t.Fatalf("err = %v", err)
	}
}

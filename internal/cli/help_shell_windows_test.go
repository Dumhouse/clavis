package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHelpExampleCommandWithQuotedWindowsPath(t *testing.T) {
	whoami, err := exec.LookPath("whoami.exe")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := os.ReadFile(whoami)
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "Scoop (test) %CLAVIS_UNUSED%!.exe")
	if err := os.WriteFile(exe, payload, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := helpExampleCommand(`clavis /user | findstr /C:"S-1-"`, exe)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "S-1-") {
		t.Fatalf("help example failed: %v\n%s", err, out)
	}
}

func TestHelpExampleCommandRunsEditedWindowsShellLine(t *testing.T) {
	cmd := helpExampleCommand(`echo example | findstr /C:"example"`, "")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "example" {
		t.Fatalf("edited line failed: %v\n%s", err, out)
	}
}

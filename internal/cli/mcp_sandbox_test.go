package cli

import (
	"context"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestMCPCommandSandboxPlatform(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("unsupported-platform check")
	}
	if err := checkMCPCommandSandbox(); err == nil {
		t.Fatal("sandbox was accepted on a platform without a supported backend")
	}
}

func TestMCPCommandSandboxLinux(t *testing.T) {
	if os.Getenv("CLAVIS_TEST_MCP_SANDBOX") != "1" {
		t.Skip("set CLAVIS_TEST_MCP_SANDBOX=1 on Linux with bubblewrap and user namespaces")
	}
	if err := checkMCPCommandSandbox(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runSandboxedMCPCommand(ctx, "/bin/sh", []string{"-c", `test "$CLAVIS_SANDBOX_CHECK" = fixture && test "$PWD" = /tmp`}, []string{"CLAVIS_SANDBOX_CHECK=fixture"}); err != nil {
		t.Fatalf("run isolated command: %v", err)
	}
}

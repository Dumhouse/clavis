package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

const bubblewrapPath = "/usr/bin/bwrap"

func checkMCPCommandSandbox() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("MCP command sandbox requires Linux")
	}
	if _, err := exec.LookPath(bubblewrapPath); err != nil {
		return fmt.Errorf("MCP command sandbox requires %s: %w", bubblewrapPath, err)
	}
	return nil
}

func runSandboxedMCPCommand(ctx context.Context, command string, args, entries []string) error {
	config := []string{
		"--unshare-all", "--disable-userns", "--die-with-parent", "--new-session",
		"--ro-bind", "/usr", "/usr",
		"--ro-bind-try", "/bin", "/bin", "--ro-bind-try", "/lib", "/lib",
		"--ro-bind-try", "/lib64", "/lib64", "--ro-bind-try", "/etc/ld.so.cache", "/etc/ld.so.cache",
		"--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
		"--chdir", "/tmp", "--clearenv",
		"--setenv", "PATH", "/usr/bin:/bin", "--setenv", "HOME", "/tmp",
		"--setenv", "TMPDIR", "/tmp",
	}
	for _, entry := range entries {
		key, value, _ := strings.Cut(entry, "=")
		if strings.ContainsRune(value, 0) {
			return fmt.Errorf("secret %q contains a NUL byte", key)
		}
		config = append(config, "--setenv", key, value)
	}
	// Keep secret values off the launcher command line and out of its environment.
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	childArgs := append([]string{"--args", "3", "--", command}, args...)
	child := exec.CommandContext(ctx, bubblewrapPath, childArgs...) //nolint:gosec // Fixed sandbox runner; the server authorizes the command.
	child.Env = []string{}
	child.ExtraFiles = []*os.File{reader}
	if err := child.Start(); err != nil {
		return err
	}
	_ = reader.Close()
	writeDone := make(chan error, 1)
	go func() {
		_, err := io.WriteString(writer, strings.Join(config, "\x00")+"\x00")
		_ = writer.Close()
		writeDone <- err
	}()
	waitErr := child.Wait()
	writeErr := <-writeDone
	if waitErr != nil {
		return waitErr
	}
	return writeErr
}

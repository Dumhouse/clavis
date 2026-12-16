//go:build !windows

package cli

import (
	"os/exec"
	"strings"
)

func helpShellCommand(line, exe string) *exec.Cmd {
	if exe != "" {
		line = "'" + strings.ReplaceAll(exe, "'", `'\''`) + "'" + line
	}
	return exec.Command("sh", "-c", line) //nolint:gosec // G204: the user typed or confirmed this line
}

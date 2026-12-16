package cli

import (
	"os/exec"
	"syscall"
)

func helpShellCommand(line, exe string) *exec.Cmd {
	cmd := exec.Command("cmd.exe")
	if exe != "" {
		// Expansion avoids interpreting percent signs in the executable path.
		cmd.Env = append(cmd.Environ(), "CLAVIS_HELP_EXE="+exe)
		line = `"%CLAVIS_HELP_EXE%"` + line
	}
	// cmd.exe has its own parser, so the quoting performed by exec.Command
	// for normal Windows arguments does not work for a /C command line.
	// /S strips the outer pair of quotes while preserving those in the line.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /D /V:OFF /S /C "` + line + `"`}
	return cmd
}

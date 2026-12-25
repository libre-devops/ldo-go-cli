package secretcommand

import (
	"context"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// throughCmd is line, ready to be run by the system's own cmd.exe. That is what Windows would
// start for a batch file by itself, but for /d: what a person has it run first (AutoRun) could
// print something. With /s it takes off the outer quotes only.
func throughCmd(ctx context.Context, line string) (*exec.Cmd, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	running := exec.CommandContext(ctx, filepath.Join(system, "cmd.exe"))
	running.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + line + `"`}
	return running, nil
}

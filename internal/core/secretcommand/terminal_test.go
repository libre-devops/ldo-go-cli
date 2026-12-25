//go:build !windows

package secretcommand

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
)

func TestACommandThatIsStoppedGivesNoSecret(t *testing.T) {
	holds(t, refusal(t, Runner{}, errs.Auth, command(t, "/bin/sh", "-c", "echo s3cret; kill -TERM $$")), "sh was stopped by signal 15")
}

func TestAFileThatIsNoProgramSaysWhatTheSystemSays(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "op")
	if err := os.WriteFile(broken, []byte("\x7fELF broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(broken, 0o755); err != nil {
		t.Fatal(err)
	}
	holds(t, refusal(t, Runner{}, errs.Auth, command(t, broken)), "op could not be run for password_command: Exec format error",
		"check that op works by itself")
}

// Ctrl+C goes to the tool and to the command alike.
func TestCtrlCEndsBothTheToolAndTheCommand(t *testing.T) {
	for _, manner := range []string{"willing", "stubborn"} {
		file := filepath.Join(t.TempDir(), "started")
		tool := toolReading(t, commandfake.Words(t, "wait", file, manner))
		tool.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var out bytes.Buffer
		tool.Stdout, tool.Stderr = &out, &out
		if err := tool.Start(); err != nil {
			t.Fatal(err)
		}
		var id int
		for until := time.Now().Add(15 * time.Second); id == 0 && time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
			data, _ := os.ReadFile(file)
			id, _ = strconv.Atoi(string(data))
		}
		if err := syscall.Kill(-tool.Process.Pid, syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		if err := tool.Wait(); err != nil || strings.TrimSpace(out.String()) != `"" context canceled ""` {
			t.Errorf("%s: %s %v", manner, out.String(), err)
		}
		if err := syscall.Kill(id, 0); id == 0 || !errors.Is(err, syscall.ESRCH) {
			t.Errorf("%s: the command %d is still there: %v", manner, id, err)
		}
	}
}

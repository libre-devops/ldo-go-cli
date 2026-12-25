package secretcommand

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/commandfake"
)

func batch(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestABatchFileGetsItsWordsAsTheyAre(t *testing.T) {
	show := commandfake.Words(t, "words")
	for _, folder := range []string{"bin", "my & bin (x)"} {
		path := filepath.Join(t.TempDir(), folder, "show.cmd")
		batch(t, path, fmt.Sprintf(`@"%s" %s %%*`, show[0], show[1]))
		words := []string{"plain", "with space", "", "a&b|c<d>e(f)", "$HOME `x` 'y'", `C:\dir\`, "p£ss"}
		if got := gives(t, append([]string{path}, words...)...); got != fmt.Sprintf("%+q", words) {
			t.Errorf("%s: %s", folder, got)
		}
		holds(t, refusal(t, Runner{}, errs.Config, command(t, path, "%PATH%")),
			"password_command cannot be run: Windows runs show.cmd through cmd.exe", "a program that ends in .exe takes any word")
	}
}

func TestABatchFileIsRunByTheSystemsOwnCmdWithoutWhatAPersonHasItRunFirst(t *testing.T) {
	running, err := prepared(t.Context(), `C:\Tools\az.CMD`, []string{"a b"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(os.Getenv("SYSTEMROOT"), "System32", "cmd.exe"); !strings.EqualFold(running.Path, want) {
		t.Error(running.Path)
	}
	if line := running.SysProcAttr.CmdLine; line != `cmd.exe /d /s /c ""C:\Tools\az.CMD" "a b""` {
		t.Error(line)
	}
}

func TestABatchFileThatFailsGivesNoSecret(t *testing.T) {
	for _, ending := range []string{"exit /b 3", "cmd /d /c exit 3"} {
		path := filepath.Join(t.TempDir(), "show.cmd")
		batch(t, path, "@echo s3cret\r\n@"+ending)
		holds(t, refusal(t, Runner{}, errs.Auth, command(t, path)), "show.cmd ended with exit code 3, so password_command gave no")
	}
}

func TestABatchFileDoesNotFindAProgramLeftInTheCurrentFolder(t *testing.T) {
	base := t.TempDir()
	batch(t, filepath.Join(base, "bin", "show.cmd"), "@helper")
	batch(t, filepath.Join(base, "bin", "helper.cmd"), "@echo the real one")
	batch(t, filepath.Join(base, "repository", "helper.cmd"), "@echo planted")
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(base, "repository"))
	t.Setenv("PATH", filepath.Join(base, "bin")+";"+os.Getenv("PATH"))
	if got := gives(t, "show"); got != "the real one" {
		t.Error(got)
	}
	t.Chdir(before) // Windows does not remove a folder that is in use
}

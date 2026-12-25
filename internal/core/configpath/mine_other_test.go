//go:build !windows

package configpath

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

func written(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// here is this system with files of the test's own for what it reads.
func here(t *testing.T, groups, mounts string) system {
	t.Helper()
	return system{uid: os.Getuid(), groups: written(t, "group", groups), mounts: written(t, "mounts", mounts)}
}

func TestAConfigFileThatOthersCanChangeStartsNoProgram(t *testing.T) {
	config := ownConfig(t, t.TempDir())
	for _, mode := range []os.FileMode{0o602, 0o622, 0o666, 0o777} {
		if err := os.Chmod(config, mode); err != nil {
			t.Fatal(err)
		}
		err := RequireOwn(config, "token_command")
		if !errs.Is(err, errs.Config) || err.Error() != "token_command is not run, because other accounts can change "+config ||
			errs.HintOf(err) != "let only yourself write to it: chmod go-w "+config {
			t.Errorf("%o: %v (%s)", mode, err, errs.HintOf(err))
		}
	}
	for _, mode := range []os.FileMode{0o400, 0o600, 0o644, 0o755} {
		if err := os.Chmod(config, mode); err != nil {
			t.Fatal(err)
		}
		if err := RequireOwn(config, "token_command"); err != nil {
			t.Errorf("%o: %v", mode, err)
		}
	}
}

func TestAGroupThatIsYoursAloneMayWriteToIt(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	config := written(t, "config.toml", "")
	if err := os.Chmod(config, 0o664); err != nil {
		t.Fatal(err)
	}
	details, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	_, group := ownersOf(details)
	for _, test := range []struct {
		name, members string
		number        int
		yours         bool
	}{
		{me.Username, "", group, true},
		{me.Username, me.Username, group, true},
		{me.Username, me.Username + ",ben", group, false},
		{"staff", "", group, false},
		{me.Username, "", group + 1, false},
	} {
		groups := fmt.Sprintf("root:x:0:\nother:x:%d:ben\n%s:x:%d:%s\n", group+7, test.name, test.number, test.members)
		err := here(t, groups, "").requireMine(config, "token_command")
		if (err == nil) != test.yours {
			t.Errorf("%+v: %v", test, err)
		}
	}
	missing := system{uid: os.Getuid(), groups: filepath.Join(t.TempDir(), "missing")}
	if err := missing.requireMine(config, "token_command"); err == nil {
		t.Error("a group is taken for yours with nothing to say so")
	}
}

func TestAConfigFileOfAnotherAccountStartsNoProgram(t *testing.T) {
	config := written(t, "config.toml", "")
	details, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := ownersOf(details)
	other := system{uid: owner + 1}
	err = other.requireMine(config, "token_command")
	if owner == 0 { // a file of root's is as good as your own
		if err != nil {
			t.Error(err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "belongs to another account") {
		t.Error(err)
	}
	if err := other.requireMine(filepath.Join(t.TempDir(), "missing"), "token_command"); err == nil {
		t.Error("a file that is not there is taken for yours")
	}
}

func TestASpaceInItsPathIsQuotedInTheCommandToPaste(t *testing.T) {
	config := ownConfig(t, filepath.Join(t.TempDir(), "my home"))
	if err := os.Chmod(config, 0o666); err != nil {
		t.Fatal(err)
	}
	if hint := errs.HintOf(RequireOwn(config, "token_command")); !strings.HasSuffix(hint, "chmod go-w '"+config+"'") {
		t.Error(hint)
	}
}

func TestWindowsSaysWhoCanChangeAFileThatWSLSeesOnAWindowsDrive(t *testing.T) {
	config := written(t, "config.toml", "")
	if err := os.Chmod(config, 0o777); err != nil {
		t.Fatal(err)
	}
	folder, err := filepath.EvalSymlinks(filepath.Dir(config))
	if err != nil {
		t.Fatal(err)
	}
	if err := here(t, "", `C:\134 `+folder+` 9p rw,aname=drvfs;path=C:\ 0 0`+"\n").requireMine(config, "token_command"); err != nil {
		t.Error(err)
	}
	if err := here(t, "", "/dev/sdd "+folder+" ext4 rw 0 0\n").requireMine(config, "token_command"); err == nil {
		t.Error("a file that everyone can change is taken")
	}
}

func TestAWindowsDriveIsKnownFromWSL(t *testing.T) {
	seen := 0
	for _, shared := range sharedcases.Cases(t, "secret-command") {
		if sharedcases.Text(shared, "kind") != "mount" {
			continue
		}
		seen++
		path := sharedcases.Text(shared, "path")
		windows, _ := shared.Get("windows")
		if got := here(t, "", sharedcases.Text(shared, "mounts")).onAWindowsDrive(path); got != windows {
			t.Errorf("%s: %v", sharedcases.Name(shared), got)
		}
		if (system{mounts: "/nowhere/mounts"}).onAWindowsDrive(path) {
			t.Errorf("%s: known without anything to say so", sharedcases.Name(shared))
		}
	}
	if seen < 10 {
		t.Errorf("only %d cases", seen)
	}
}

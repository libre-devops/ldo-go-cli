package configpath

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

const onWindows = runtime.GOOS == "windows"

// ownConfig is your own config file, whose usual place is in folder for this test. The fake
// that others have imports this package, so it cannot be used here.
func ownConfig(t *testing.T, folder string) string {
	t.Helper()
	t.Setenv("LDO_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", folder)
	t.Setenv("APPDATA", folder)
	path := filepath.Join(folder, "ldo", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheDefaultPathFollowsTheEnvironment(t *testing.T) {
	own := ownConfig(t, t.TempDir())
	if got := Default(); got != own {
		t.Error(got)
	}
	t.Setenv("LDO_CONFIG", "~/elsewhere.toml")
	if got := Default(); strings.HasPrefix(got, "~") || !strings.HasSuffix(got, "elsewhere.toml") {
		t.Error(got)
	}
	if got := Own(); got != own { // whatever the variable says
		t.Error(got)
	}
}

func TestTheUsualPlaceIsInYourHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("APPDATA", "")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	want := filepath.Join(home, ".config", "ldo", "config.toml")
	if onWindows {
		want = filepath.Join(home, "AppData", "Roaming", "ldo", "config.toml")
	}
	if got := Own(); got != want {
		t.Error(got)
	}
	if got := ExpandHome("~/certs"); got != filepath.Join(home, "certs") {
		t.Error(got)
	}
}

func TestAProgramIsRunFromYourOwnConfigFileAndNoOther(t *testing.T) {
	own := ownConfig(t, t.TempDir())
	if err := RequireOwn(own, "password_command"); err != nil {
		t.Error(err)
	}
	folder := t.TempDir()
	other := filepath.Join(folder, "config.toml")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{other, filepath.Join(folder, "missing.toml"), ""} {
		err := RequireOwn(path, "password_command")
		if !errs.Is(err, errs.Config) || err.Error() != "password_command is only run from your own config file, and "+path+" is another" ||
			!strings.Contains(errs.HintOf(err), "put the profile in "+own) {
			t.Errorf("%s: %v (%s)", path, err, errs.HintOf(err))
		}
	}
	if err := os.Remove(own); err != nil {
		t.Fatal(err)
	}
	if err := RequireOwn(other, "password_command"); err == nil {
		t.Error("another file is taken for your own while you have none")
	}
}

func TestAConfigFileByAnotherNameOfYourOwnIsStillYours(t *testing.T) {
	own := ownConfig(t, t.TempDir())
	t.Chdir(filepath.Dir(own))
	if err := RequireOwn("config.toml", "password_command"); err != nil {
		t.Error(err)
	}
	if onWindows {
		return // making links needs privileges there
	}
	link := filepath.Join(t.TempDir(), "link.toml")
	if err := os.Symlink(own, link); err != nil {
		t.Fatal(err)
	}
	if err := RequireOwn(link, "password_command"); err != nil {
		t.Error(err)
	}
}

package process

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const onWindows = runtime.GOOS == "windows"

// install is a program called az in folder, which prints says.
func install(t *testing.T, folder, says string) string {
	t.Helper()
	name, text := "az", "#!/bin/sh\necho "+says+"\n"
	if onWindows {
		name, text = "az.cmd", "@echo "+says+"\r\n"
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func onPath(t *testing.T, folders ...string) {
	t.Helper()
	t.Setenv("PATH", strings.Join(folders, string(os.PathListSeparator)))
}

func TestAProgramLeftInTheCurrentFolderNeverHidesTheOneOnPath(t *testing.T) {
	base := t.TempDir()
	installed := install(t, filepath.Join(base, "bin"), "the real one")
	install(t, filepath.Join(base, "repository"), "planted")
	t.Chdir(filepath.Join(base, "repository"))
	onPath(t, filepath.Join(base, "bin"))
	if found, err := FindProgram("az"); err != nil || found != installed {
		t.Errorf("%s %v", found, err)
	}
	if onWindows { // cmd.exe runs it, and is found through this
		t.Setenv("PATH", filepath.Join(base, "bin")+";"+os.Getenv("SYSTEMROOT")+`\System32`)
	}
	if out, err := (&Command{Name: "az"}).Run(context.Background()); err != nil || strings.TrimSpace(out) != "the real one" {
		t.Errorf("%q %v", out, err)
	}
}

func TestOnlyTheFoldersThatPathGivesInFullAreLookedIn(t *testing.T) {
	for _, entry := range []string{"", ".", "repository", filepath.Join("..", "x")} {
		base := t.TempDir()
		install(t, filepath.Join(base, "x"), "planted")
		install(t, filepath.Join(base, "x", "repository"), "planted")
		installed := install(t, filepath.Join(base, "bin"), "the real one")
		t.Chdir(filepath.Join(base, "x"))
		onPath(t, entry)
		if found, err := FindProgram("az"); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("%q leads to %s: %v", entry, found, err)
		}
		onPath(t, entry, filepath.Join(base, "bin"))
		if found, err := FindProgram("az"); err != nil || found != installed {
			t.Errorf("with %q first: %s %v", entry, found, err)
		}
		t.Chdir(base) // Windows does not remove a folder that is in use
	}
}

func TestTheFirstFolderOnPathWithTheProgramWins(t *testing.T) {
	base := t.TempDir()
	first := install(t, filepath.Join(base, "first"), "one")
	install(t, filepath.Join(base, "second"), "two")
	// A folder is no program.
	if err := os.MkdirAll(filepath.Join(base, "folder", filepath.Base(first)), 0o700); err != nil {
		t.Fatal(err)
	}
	onPath(t, filepath.Join(base, "missing"), filepath.Join(base, "folder"), filepath.Join(base, "first"), filepath.Join(base, "second"))
	if found, err := FindProgram("az"); err != nil || found != first {
		t.Errorf("%s %v", found, err)
	}
	if found, err := FindProgram("terraform"); err == nil {
		t.Errorf("found %s", found)
	}
}

func TestAFileThatMayNotBeRunIsNoProgram(t *testing.T) {
	if onWindows {
		t.Skip("there it is the ending that says so")
	}
	base := t.TempDir()
	if err := os.Chmod(install(t, filepath.Join(base, "first"), "one"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := install(t, filepath.Join(base, "second"), "two")
	onPath(t, filepath.Join(base, "first"), filepath.Join(base, "second"))
	if found, err := FindProgram("az"); err != nil || found != second {
		t.Errorf("%s %v", found, err)
	}
	if found, ok := ProgramAt(filepath.Join(base, "first", "az")); ok {
		t.Errorf("found %s", found)
	}
}

func TestWindowsKnowsAProgramByItsEnding(t *testing.T) {
	folder := t.TempDir()
	for _, name := range []string{"bw", "bw.cmd", "op.exe", "op.cmd", "notes.txt", "python3.11.exe"} {
		if err := os.WriteFile(filepath.Join(folder, name), nil, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]string{
		"bw":         "bw.cmd", // not the script for a shell beside it
		"op":         "op.exe",
		"op.cmd":     "op.cmd",
		"python3.11": "python3.11.exe",
		"notes":      "",
		"notes.txt":  "",
	} {
		path := filepath.Join(folder, name)
		found, ok := programAt(path, endings(path, "windows", ".COM;.EXE;;.BAT;.CMD"))
		if ok != (want != "") || ok && found != filepath.Join(folder, want) {
			t.Errorf("%s: %s", name, found)
		}
	}
	if known := endings(`C:\Tools\op`, "windows", ""); !slices.Equal(known, []string{".com", ".exe", ".bat", ".cmd"}) {
		t.Error(known)
	}
}

func TestTheProgramsWindowsComesWithAreFound(t *testing.T) {
	if !onWindows {
		t.Skip("only Windows has them")
	}
	system := filepath.Join(os.Getenv("SYSTEMROOT"), "System32")
	for name, want := range map[string]string{
		"cmd":        filepath.Join(system, "cmd.exe"),
		"powershell": filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"),
	} {
		if found, err := FindProgram(name); err != nil || !strings.EqualFold(found, want) {
			t.Errorf("%s: %s %v", name, found, err)
		}
	}
}

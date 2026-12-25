package policy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// temporary is a new folder that the copies go in, which has to be empty at the end.
func temporary(t *testing.T) string {
	t.Helper()
	folder := t.TempDir()
	t.Setenv(temporaryVariable(runtime.GOOS), folder)
	t.Cleanup(func() {
		if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
			t.Errorf("left behind: %v %v", left, err)
		}
	})
	return folder
}

func TestTheScratchFolderGoesAtTheEndWhateverHappens(t *testing.T) {
	folder := temporary(t)
	work := func(folder string) error {
		return os.WriteFile(filepath.Join(folder, "it.txt"), nil, 0o444)
	}
	if err := scratch(false, func(scratch string) error {
		if filepath.Dir(scratch) != folder || !strings.HasPrefix(filepath.Base(scratch), "ldo-go-tfpolicy-") {
			t.Error(scratch)
		}
		return work(scratch)
	}); err != nil {
		t.Error(err)
	}
	// What a check says of its own, and that the run is stopped, are passed on as they are.
	for _, ended := range []error{context.Canceled, errs.Inputf("no")} {
		if err := scratch(true, func(folder string) error { return errors.Join(work(folder), ended) }); !errors.Is(err, ended) || errs.Is(err, errs.Command) {
			t.Error(err)
		}
	}
	func() {
		defer func() { _ = recover() }()
		_ = scratch(true, func(folder string) error { panic(work(folder)) })
	}()
}

func TestACopyThatCannotBeMadeIsAnErrorThatSaysWhatToCheck(t *testing.T) {
	temporary(t)
	for problem, words := range map[syscall.Errno]string{syscall.ENOSPC: "o space left on device", syscall.EACCES: "ermission denied"} {
		err := scratch(false, func(string) error { return &fs.PathError{Op: "open", Path: "plugin", Err: problem} })
		if !errs.Is(err, errs.Command) || !strings.HasPrefix(err.Error(), "cannot work on a copy of the policies: ") ||
			!strings.HasSuffix(err.Error(), words+": 'plugin'") {
			t.Error(err)
		}
		if want := "check that it can be read, and that the folder " + temporaryVariable(runtime.GOOS) + " names has room for it"; errs.HintOf(err) != want {
			t.Error(errs.HintOf(err))
		}
	}
	same(t, temporaryVariable("linux")+temporaryVariable("windows"), "TMPDIRTMP")
	t.Setenv(temporaryVariable(runtime.GOOS), filepath.Join(t.TempDir(), "nowhere"))
	if err := scratch(false, nil); !errs.Is(err, errs.Command) {
		t.Error(err)
	}
}

// start runs a program that waits for what is typed, until the end of the test at most.
func start(t *testing.T, path string, args ...string) *exec.Cmd {
	t.Helper()
	command := exec.Command(path, args...)
	if _, err := command.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill() })
	return command
}

func TestWhatStillRunsFromTheFolderIsStoppedAndNothingElse(t *testing.T) {
	cat, err := exec.LookPath("cat")
	if runtime.GOOS != "linux" || err != nil {
		t.Skip("runs a program from a copy of its file")
	}
	temporary(t)
	var inside, outside *exec.Cmd
	if err := scratch(true, func(folder string) error {
		copied := filepath.Join(folder, "cat")
		if err := copyFile(cat, copied); err != nil {
			return err
		}
		inside = start(t, copied)
		outside = start(t, cat, "-", folder) // from elsewhere, though the folder is on its command line
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := inside.Wait(); err == nil || err.Error() != "signal: killed" {
		t.Error(err)
	}
	if err := outside.Process.Signal(syscall.Signal(0)); err != nil {
		t.Errorf("a program from elsewhere is stopped: %v", err)
	}
}

// looking makes what is running each of looks in turn, and what is stopped only noted.
func looking(t *testing.T, looks ...[]program) *[]int {
	t.Helper()
	list, end := started, stop
	t.Cleanup(func() { started, stop = list, end })
	stopped := []int{}
	started = func() []program {
		look := looks[0]
		if len(looks) > 1 {
			looks = looks[1:]
		}
		return look
	}
	stop = func(id int) { stopped = append(stopped, id) }
	return &stopped
}

func TestAProgramThatIsStoppedIsWaitedForButNotForEver(t *testing.T) {
	path := func(name string) string { return filepath.Join("/tmp", name, "bin", "plugin") }
	plugin := program{7, path("made-up")}
	stopped := looking(t, []program{plugin, {8, "/usr/bin/other"}, {9, path("made-up-too")}}, []program{plugin}, nil)
	stopPrograms("made-up", time.Minute)
	same(t, *stopped, []int{7, 7})
	stopped = looking(t, []program{plugin})
	stopPrograms("made-up", 0)
	same(t, *stopped, []int{7})
}

func TestWhatRunsIsListedByWhatTheSystemHas(t *testing.T) {
	asked := []string{}
	says := runner(func(request process.Request) (process.Result, error) {
		asked = append(asked, request.Path)
		return process.Result{Stdout: "  12 /tmp/a folder/plugin\n 4\nId Path\n\r\n34 C:\\plugin.exe\r\n"}, nil
	})
	look := func(name string) (string, error) { return "/found/" + name, nil }
	want := []program{{12, "/tmp/a folder/plugin"}, {34, `C:\plugin.exe`}}
	same(t, running("darwin", "", look, says), want)
	same(t, running("windows", "", look, says), want)
	// By its full path, so that one in the current folder is not in the way of it on Windows.
	same(t, asked, []string{"/found/ps", "/found/powershell"})
	missing := runner(func(process.Request) (process.Result, error) { return process.Result{}, exec.ErrNotFound })
	same(t, len(running("darwin", "", look, missing)), 0)
	nowhere := func(string) (string, error) { return "", exec.ErrNotFound }
	same(t, len(running("windows", "", nowhere, says)), 0)
	same(t, len(asked), 2)
}

func TestLinuxKeepsThePathOfEachProgramInALink(t *testing.T) {
	proc := t.TempDir()
	t.Chdir(proc)
	for _, name := range []string{"7", "8"} {
		if err := os.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	links(t, map[string]string{"7/exe": "/tmp/here/plugin"})
	if got := running("linux", proc, nil, nil); !reflect.DeepEqual(got, []program{{7, "/tmp/here/plugin"}, {8, ""}}) {
		t.Error(got)
	}
}

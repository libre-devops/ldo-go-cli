package policy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
)

// procFolder is where Linux keeps what every running program was started from.
const procFolder = "/proc"

// going is how long a program that is stopped may take to go.
const going = 5 * time.Second

// scratch gives work an empty folder to put copies in, so that no check changes a policy or a
// test. The folder goes when work ends, however it ends. A Command error when a copy cannot
// be made there, as on a full disk.
//
// With programs, those still running from it are stopped before it goes: tfpolicy leaves the
// plugins it starts running, and Windows removes no file of a program that runs.
func scratch(programs bool, work func(folder string) error) error {
	err := inFolder(programs, work)
	if err == nil || errs.As(err) != nil || errors.Is(err, context.Canceled) {
		return err
	}
	path := ""
	if fault := new(fs.PathError); errors.As(err, &fault) {
		path = fault.Path
	}
	return errs.Commandf("cannot work on a copy of the policies: %s", textfiles.OSFault(err, path)).
		WithHint("check that it can be read, and that the folder %s names has room for it", temporaryVariable(runtime.GOOS))
}

func inFolder(programs bool, work func(folder string) error) error {
	folder, err := os.MkdirTemp("", brand.Command+"-tfpolicy-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(folder) }()
	if programs {
		defer stopPrograms(filepath.Base(folder), going)
	}
	return work(folder)
}

// temporaryVariable is the environment variable that says where temporary folders go.
func temporaryVariable(system string) string {
	if system == "windows" {
		return "TMP"
	}
	return "TMPDIR"
}

// program is one that is running: its id, and the path it was started from.
type program struct {
	id   int
	path string
}

// What lists the programs that are running, and what stops one: tests replace both. One that
// has ended by itself is no matter.
var (
	started = func() []program { return running(runtime.GOOS, procFolder, process.FindProgram, process.Exec{}) }
	stop    = func(id int) {
		if found, err := os.FindProcess(id); err == nil {
			_ = found.Kill()
		}
	}
)

// stopPrograms stops the programs that run from the scratch folder called name, and no other,
// and waits for them to go, which takes a moment on Windows, but not for longer than wait.
// The name is made up for each such folder, so nothing else has it in its path.
func stopPrograms(name string, wait time.Duration) {
	below := string(filepath.Separator) + name + string(filepath.Separator)
	for until := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		left := false
		for _, one := range started() {
			if strings.Contains(one.path, below) {
				left = true
				stop(one.id)
			}
		}
		if !left || !time.Now().Before(until) { // the clock of Windows may not have moved
			return
		}
	}
}

// running is the programs that are running, as far as system tells: nothing when what lists
// them is not there.
func running(system, proc string, look process.LookPath, runner process.Runner) []program {
	var found []program
	if system == "linux" {
		folders, _ := filepath.Glob(filepath.Join(proc, "[0-9]*"))
		for _, folder := range folders {
			id, _ := strconv.Atoi(filepath.Base(folder))
			// None for one that has ended since, or is another user's.
			path, _ := os.Readlink(filepath.Join(folder, "exe"))
			found = append(found, program{id, path})
		}
		return found
	}
	listing := process.Request{Path: "ps", Args: []string{"-axww", "-o", "pid=,comm="}}
	if system == "windows" {
		listing = process.Request{Path: "powershell", Args: []string{"-NoProfile", "-NonInteractive", "-Command",
			"Get-Process | ForEach-Object { '{0} {1}' -f $_.Id, $_.Path }"}}
	}
	path, err := look(listing.Path)
	if err != nil {
		return nil
	}
	listing.Path = path
	// It is not stopped with the rest when a person stops the whole run.
	said, err := runner.Run(context.Background(), listing)
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(said.Stdout, "\n") {
		number, path, _ := strings.Cut(strings.TrimSpace(line), " ")
		if id, err := strconv.Atoi(number); err == nil && path != "" {
			found = append(found, program{id, strings.TrimSpace(path)})
		}
	}
	return found
}

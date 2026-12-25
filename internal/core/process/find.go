package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// FindProgram is where the program called name is, in full: an error when PATH does not lead
// to it.
//
// exec.LookPath looks in the current folder too, on Windows before any other, and then refuses
// what it finds there: a file left in a folder you work in, such as a cloned repository, would
// hide the program of that name. Only the folders that PATH gives in full are looked in here.
func FindProgram(name string) (string, error) {
	for _, folder := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(folder) {
			continue
		}
		if found, ok := ProgramAt(filepath.Join(folder, name)); ok {
			return found, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// ProgramAt is path when a program is there, with the ending that Windows lets a name go
// without, and whether there is one.
func ProgramAt(path string) (string, bool) {
	return programAt(path, endings(path, runtime.GOOS, os.Getenv("PATHEXT")))
}

func programAt(path string, endings []string) (string, bool) {
	for _, ending := range endings {
		// It is given in full, so it is looked for there and nowhere else.
		if found, err := exec.LookPath(path + ending); err == nil {
			return found, true
		}
	}
	return "", false
}

// endings are what can follow path for a program to be there. Windows lets a name go without
// its ending, and a file whose own is not one that PATHEXT lists is no program there.
func endings(path, system, pathExt string) []string {
	if system != "windows" {
		return []string{""}
	}
	if pathExt == "" {
		pathExt = ".com;.exe;.bat;.cmd"
	}
	known := strings.FieldsFunc(strings.ToLower(pathExt), func(char rune) bool { return char == ';' })
	if slices.Contains(known, strings.ToLower(filepath.Ext(path))) {
		return []string{""}
	}
	return known
}

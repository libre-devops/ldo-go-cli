package colour

import (
	"os"
	"path/filepath"
	"testing"
)

// /dev/null is a character device, as a terminal is, and is no terminal: the Python ldo
// asks isatty, which says so, and writes a page sent there to stdout and no colour.
func TestADeviceThatIsNoTerminalIsNotATerminal(t *testing.T) {
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Skip(err)
	}
	defer func() { _ = null.Close() }()
	if info, err := null.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		t.Skipf("%s is no character device here", os.DevNull)
	}
	if IsTerminal(null) {
		t.Errorf("%s was taken for a terminal", os.DevNull)
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "")
	Use(nil)
	if Wanted(null) {
		t.Errorf("colour was wanted on %s", os.DevNull)
	}
}

func TestAFileAndNoFileAreNotTerminals(t *testing.T) {
	file, err := os.Create(filepath.Join(t.TempDir(), "out.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if IsTerminal(file) || IsTerminal(nil) {
		t.Error("a file, or none, was taken for a terminal")
	}
}

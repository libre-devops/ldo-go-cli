package render

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/term"
)

// terminalWidth is how many columns there are for a table on the terminal behind file, as
// Python's shutil.get_terminal_size has it: COLUMNS when that is set, else those of the window,
// else 80 where the window does not say, as with a terminal that a program made.
func terminalWidth(file *os.File) int {
	if columns, err := strconv.Atoi(strings.TrimSpace(os.Getenv("COLUMNS"))); err == nil && columns > 0 {
		return columns
	}
	if width, _, err := term.GetSize(int(file.Fd())); err == nil && width > 0 {
		return width
	}
	return 80
}

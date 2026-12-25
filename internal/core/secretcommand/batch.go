package secretcommand

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// cmdChanges are what cmd.exe can change in a batch file's arguments, even inside quotes.
const cmdChanges = `"%!^`

// prepared is program with words, ready to be run: an error for a word that would not reach it
// as it is, which only a Windows batch file has.
func prepared(ctx context.Context, program string, words []string) (*exec.Cmd, error) {
	ending := strings.ToLower(filepath.Ext(program))
	if runtime.GOOS != "windows" || ending != ".bat" && ending != ".cmd" {
		return exec.CommandContext(ctx, program, words...), nil
	}
	line, err := batchCommandLine(program, words)
	if err != nil {
		return nil, err
	}
	return throughCmd(ctx, line)
}

// batchCommandLine is what cmd.exe is given to run a Windows batch file with words. Inside
// quotes it leaves all but a few characters alone: an error for a word with one.
func batchCommandLine(program string, words []string) (string, error) {
	line := quoted(program)
	for _, word := range words {
		if strings.ContainsFunc(word, func(char rune) bool { return char < ' ' || strings.ContainsRune(cmdChanges, char) }) {
			name := program[strings.LastIndexAny(program, `\/`)+1:]
			//lint:ignore ST1005 Windows is a name
			return "", fmt.Errorf("Windows runs %s through cmd.exe, which can change %s and line breaks in a word",
				name, strings.Join(strings.Split(cmdChanges, ""), " "))
		}
		line += " " + quoted(word)
	}
	return line, nil
}

// quoted is word in quotes. A backslash before the closing one is doubled, or the program would
// take that quote for one of the word's own.
func quoted(word string) string {
	ending := len(word) - len(strings.TrimRight(word, `\`))
	return `"` + word + strings.Repeat(`\`, ending) + `"`
}

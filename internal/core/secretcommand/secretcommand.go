// Package secretcommand has a secret from another program: a profile's password_command, and
// its like.
//
// A password manager, a vault or a script can keep a secret, and a profile says how to ask it:
// password_command = ["op", "read", "op://Work/ServiceNow/password"]. The command is run when
// the secret is needed. What it prints is used, and kept nowhere.
//
// A config file that can name a command can start any program, so:
//
//   - only your own config file can (configpath.RequireOwn);
//   - the program gets the words as they are, with no shell to read them;
//   - it is found on PATH, or given in full, and never taken from the current folder.
//
// The command must print the secret and nothing else, on one line, or it is an error: a
// password manager that is locked must not have its complaint sent somewhere as a password.
// The secret is never shown or logged, and no error repeats what was printed.
package secretcommand

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/configpath"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// Command is a command that prints a secret, as a profile gives it.
type Command struct {
	// Setting is the key that gives it, such as password_command.
	Setting string
	// Words are the program, then each of its arguments.
	Words []string
	// Config is the config file it is in.
	Config string
}

// String names the setting only: a word can be the secret, put there by mistake.
func (c Command) String() string { return "Command(setting=" + c.Setting + ")" }

// GoString is String, so %#v leaves the words out too.
func (c Command) GoString() string { return c.String() }

// ProgramName is the program's name, as the profile has it. Show it only once Program has found
// it: until then it may be the secret, put there by mistake.
func (c Command) ProgramName() string { return filepath.Base(c.Words[0]) }

// Program is the program the command starts, in full: a Config error when it would not be run.
// It is not run to find out.
func (c Command) Program() (string, error) {
	if err := configpath.RequireOwn(c.Config, c.Setting); err != nil {
		return "", err
	}
	var program string
	var found bool
	switch first := c.Words[0]; {
	case filepath.IsAbs(first):
		program, found = process.ProgramAt(first)
	case filepath.Base(first) == first:
		path, err := process.FindProgram(first)
		program, found = path, err == nil
	default:
		return "", errs.Configf("%s must start with a program's name, or its full path", c.Setting).
			WithHint("nothing in it is expanded: write '~' and variables out in full")
	}
	if !found {
		return "", errs.Configf("the program that %s starts with was not found", c.Setting).
			WithHint("check that it is installed and on PATH, or give its full path; a script is started by the " +
				"program that runs it")
	}
	if _, err := prepared(context.Background(), program, c.Words[1:]); err != nil {
		return "", errs.Configf("%s cannot be run: %v", c.Setting, err).
			WithHint("a program that ends in .exe takes any word: pwsh, say, to run a script of yours")
	}
	return program, nil
}

// secretIn is the secret in what a command printed, which is all of it but the line ending: an
// error, saying why, for anything that is not one line of text.
func secretIn(printed []byte) (string, error) {
	printed = bytes.TrimPrefix(printed, []byte("\ufeff"))
	if !utf8.Valid(printed) {
		return "", errors.New("it is not UTF-8 text")
	}
	text := strings.TrimSuffix(strings.TrimSuffix(string(printed), "\n"), "\r")
	switch {
	case text == "":
		return "", errors.New("there is nothing in it")
	case strings.ContainsAny(text, "\r\n"):
		return "", errors.New("it is more than one line")
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", errors.New("it has a control character in it")
	}
	return text, nil
}

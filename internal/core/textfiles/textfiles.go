// Package textfiles changes text files in place as they were written: UTF-8 with or
// without a byte order mark, either line ending, and a whole new file renamed into place
// so nothing ever reads half of one.
package textfiles

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

const bom = "\xef\xbb\xbf"

// File is a file's text (without a byte order mark), and how it was written.
type File struct {
	Path    string
	Text    string
	BOM     bool
	Newline string
}

// NotTextError is a file that is not UTF-8 text: Line is the first that is not. It is an
// Input error too.
type NotTextError struct {
	Line int
	err  *errs.Error
}

func (e *NotTextError) Error() string { return e.err.Error() }

func (e *NotTextError) Unwrap() error { return e.err }

// Read is the file at path: an Input error when it cannot be read, and a NotTextError when
// it is not UTF-8.
func Read(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, errs.Inputf("cannot read %s: %s", path, Reason(err))
	}
	if !utf8.Valid(data) {
		return File{}, &NotTextError{Line: badLine(data), err: errs.Inputf("%s is not UTF-8 text", path)}
	}
	text, marked := strings.CutPrefix(string(data), bom)
	newline := "\n"
	if strings.Contains(text, "\r\n") {
		newline = "\r\n"
	}
	return File{Path: path, Text: text, BOM: marked, Newline: newline}, nil
}

// badLine is the line of the first byte that is not UTF-8.
func badLine(data []byte) int {
	at := 0
	for {
		char, size := utf8.DecodeRune(data[at:])
		if char == utf8.RuneError && size <= 1 {
			return bytes.Count(data[:at], []byte("\n")) + 1
		}
		at += size
	}
}

// rename moves the finished file into place; tests replace it to fail.
var rename = os.Rename

// Write replaces file with text, keeping its byte order mark and its permissions. The
// text goes to a temporary file beside it first, renamed over it once complete.
func Write(file File, text string) error {
	folder := filepath.Dir(file.Path)
	temporary, err := os.CreateTemp(folder, "."+filepath.Base(file.Path)+".*.tmp")
	if err != nil {
		return errs.Inputf("cannot write in %s: %s", folder, Reason(err))
	}
	name := temporary.Name()
	done := false
	defer func() {
		if !done {
			_ = os.Remove(name)
		}
	}()
	if file.BOM {
		text = bom + text
	}
	if _, err := temporary.WriteString(text); err != nil {
		_ = temporary.Close()
		return errs.Inputf("cannot write %s: %s", file.Path, Reason(err))
	}
	if err := temporary.Close(); err != nil {
		return errs.Inputf("cannot write %s: %s", file.Path, Reason(err))
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(file.Path); err == nil {
		mode = info.Mode().Perm()
	}
	// A file system without modes keeps its own.
	_ = os.Chmod(name, mode)
	if err := rename(name, file.Path); err != nil {
		return errs.Inputf("cannot write %s: %s", file.Path, Reason(err))
	}
	done = true
	return nil
}

// Reason is an operating system error without the path it repeats, in the system's own
// words for it (No such file or directory), as Python's strerror gives them.
func Reason(err error) string {
	var number syscall.Errno
	if errors.As(err, &number) {
		return systemWords(number.Error())
	}
	var path *fs.PathError
	if errors.As(err, &path) {
		return path.Err.Error()
	}
	var link *os.LinkError
	if errors.As(err, &link) {
		return link.Err.Error()
	}
	return err.Error()
}

// systemWords is an error number's text as the C library writes it. Go keeps the same
// words with the first letter lowered (unless the word is all capitals), so raising it
// gives them back.
func systemWords(text string) string {
	if len(text) < 2 || text[0] < 'a' || text[0] > 'z' || text[1] < 'a' || text[1] > 'z' {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

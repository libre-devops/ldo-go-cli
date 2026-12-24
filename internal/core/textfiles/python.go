package textfiles

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// A text file as Python reads one, for what must say of a file what the Python ldo says of
// it: its words for a file the operating system will not give, and for bytes that are not
// UTF-8, and its line endings, which the place of anything in the text is counted in.

// OSFault is why the operating system would not read path, as Python words an OSError:
// [Errno 21] Is a directory: 'rules'.
func OSFault(err error, path string) string {
	var number syscall.Errno
	if !errors.As(err, &number) {
		var held *fs.PathError
		if errors.As(err, &held) {
			return held.Err.Error()
		}
		return err.Error()
	}
	return fmt.Sprintf("[Errno %d] %s: %s", int(number), systemWords(number.Error()), util.PythonRepr(path))
}

// Decode is the text data holds, as Python reads a file opened as text with
// encoding="utf-8-sig": a byte order mark at its front passed over (a file that ends
// inside one is empty), and each line ending (\r\n, or \r alone) a line feed. When data is
// not UTF-8 there is no text, and fault says why in the words Python's decoder has for it
// ('utf-8' codec can't decode byte 0xff in position 7: invalid start byte), the position
// counted from after the mark.
func Decode(data []byte) (text, fault string) {
	mark := []byte(bom)
	if len(data) < len(mark) && bytes.HasPrefix(mark, data) {
		return "", ""
	}
	data = bytes.TrimPrefix(data, mark)
	if fault := utf8Fault(data); fault != "" {
		return "", fault
	}
	text = string(data)
	if strings.Contains(text, "\r") {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	}
	return text, ""
}

// Readable is the text data holds, as Python decodes it with errors="replace": each part of it
// that is not UTF-8 is one U+FFFD.
func Readable(data string) string {
	if utf8.ValidString(data) {
		return data
	}
	var text strings.Builder
	for rest := []byte(data); len(rest) > 0; {
		size, reason := utf8Step(rest)
		if reason == "" {
			text.Write(rest[:size])
		} else {
			text.WriteRune(utf8.RuneError)
		}
		rest = rest[size:]
	}
	return text.String()
}

// utf8Fault is why data is not UTF-8, in the words Python's decoder has for it, or "" when
// it is.
func utf8Fault(data []byte) string {
	if utf8.Valid(data) {
		return ""
	}
	for index := 0; index < len(data); {
		size, reason := utf8Step(data[index:])
		if reason == "" {
			index += size
			continue
		}
		if size == 1 {
			return fmt.Sprintf("'utf-8' codec can't decode byte 0x%02x in position %d: %s", data[index], index, reason)
		}
		return fmt.Sprintf("'utf-8' codec can't decode bytes in position %d-%d: %s", index, index+size-1, reason)
	}
	return ""
}

// The three ways Python's decoder says bytes are not UTF-8.
const (
	utf8BadStart = "invalid start byte"
	utf8BadNext  = "invalid continuation byte"
	utf8CutShort = "unexpected end of data"
)

// utf8Step reads the character rest starts with, as CPython's decoder does: its length in
// bytes, or how many bytes are at fault and why.
func utf8Step(rest []byte) (size int, reason string) {
	first := rest[0]
	follows := func(at int) bool { return rest[at]&0xC0 == 0x80 }
	switch {
	case first < 0x80:
		return 1, ""
	case first < 0xC2 || first > 0xF4:
		return 1, utf8BadStart
	case first < 0xE0:
		if len(rest) < 2 {
			return len(rest), utf8CutShort
		}
		if !follows(1) {
			return 1, utf8BadNext
		}
		return 2, ""
	}
	// Three bytes or four: the second is checked for an overlong form, a surrogate or a
	// number past the last one before the bytes are counted, so a wrong one is said to be
	// wrong even where the text ends early.
	length := 3
	if first >= 0xF0 {
		length = 4
	}
	if len(rest) < 2 {
		return len(rest), utf8CutShort
	}
	second := rest[1]
	if !follows(1) || (first == 0xE0 && second < 0xA0) || (first == 0xED && second >= 0xA0) ||
		(first == 0xF0 && second < 0x90) || (first == 0xF4 && second >= 0x90) {
		return 1, utf8BadNext
	}
	for at := 2; at < length; at++ {
		if len(rest) <= at {
			return len(rest), utf8CutShort
		}
		if !follows(at) {
			return at, utf8BadNext
		}
	}
	return length, ""
}

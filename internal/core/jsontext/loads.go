package jsontext

import (
	"errors"
	"fmt"
)

// DecodeError is why and where text is not JSON, as Python's json.JSONDecodeError says
// it: Message in the C reader's own words, at Char (counted from 0, in characters), which
// is on Line at Column (each counted from 1).
type DecodeError struct {
	Message            string
	Line, Column, Char int
}

// Error is the error as Python writes one: "Expecting value: line 1 column 1 (char 0)".
func (e *DecodeError) Error() string {
	return fmt.Sprintf("%s: line %d column %d (char %d)", e.Message, e.Line, e.Column, e.Char)
}

// TooDeep reports whether err is of text nested deeper than Python reads, for the callers
// whose Python words that another way.
func TooDeep(err error) bool {
	var failed *DecodeError
	return errors.As(err, &failed) && failed.Message == tooDeep
}

// Loads is the one value text holds, read as Python's json.loads reads it: an object
// keeps its keys in order (one given twice stays where it first stood and holds what it
// was last given), a whole number is a json.Number and any other a float64, and NaN,
// Infinity and -Infinity are read as floats. Text that is not JSON gives a *DecodeError
// that says what Python's says, for the callers whose message ends in it; a whole number
// too long for Python's int() gives the ValueError Python raises for it instead, which
// names no place.
//
//	definition, err := jsontext.Loads(text)
func Loads(text string) (any, error) {
	characters := []rune(text)
	value, failed := loads(characters, false)
	if failed != nil && failed.message == tooManyDigits {
		return nil, errors.New(intLimit(characters[failed.position:]))
	}
	if failed != nil {
		line, column := newLines(characters).at(failed.position)
		return nil, &DecodeError{Message: failed.said(), Line: line, Column: column, Char: failed.position}
	}
	return value, nil
}

// intLimit is Python's words for a whole number of more digits than its int() reads, for
// the number number starts: its digits are counted, its sign is not.
func intLimit(number []rune) string {
	digits := 0
	for index, char := range number {
		if index == 0 && char == '-' {
			continue
		}
		if !isDigit(char) {
			break
		}
		digits++
	}
	return fmt.Sprintf("Exceeds the limit (%d digits) for integer string conversion: value has %d digits; "+
		"use sys.set_int_max_str_digits() to increase the limit", maxIntDigits, digits)
}

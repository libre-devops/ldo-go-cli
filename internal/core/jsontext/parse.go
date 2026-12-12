package jsontext

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// This file and its neighbours read JSON as people and tools really write it: strictly,
// repaired when asked, and checked.
//
// Strict reading takes JSON, and documents one after another on lines of their own (JSON
// Lines, or pretty-printed documents written back to back, as jq reads them). Repairing
// also takes what people paste and tools half-write: comments, trailing commas,
// single-quoted strings, unquoted keys, Python's True, False and None, JavaScript's
// undefined, NaN and Infinity (which JSON cannot hold, so they become null), and
// documents run together on one line. Each repair is a Note saying what changed, and
// where in the text as given.
//
// Check reports all of that, and what valid JSON can still get wrong for the tools that
// read it: a key given twice, keys that differ only in case, and a byte order mark. Given
// a schema, it checks each document of valid JSON against it too.
//
// Expand replaces each string that holds a JSON object or array with what it holds, as a
// Logic App's definition or an ARM property often arrives.

// BOM is a byte order mark, which Parse drops and Check warns of.
const BOM = "\ufeff"

// Fixable is a rule repairing follows, and what it fixes as a person would list it.
type Fixable struct {
	Rule  string
	Words string
}

// Repairable is what repairing fixes, by rule, in the order a person is told of them.
var Repairable = []Fixable{
	{Rule: "comment", Words: "comments"},
	{Rule: "trailing-comma", Words: "trailing commas"},
	{Rule: "single-quote", Words: "single-quoted strings"},
	{Rule: "bare-key", Words: "unquoted keys"},
	{Rule: "literal", Words: "Python's True, False and None, and JavaScript's undefined"},
	{Rule: "non-finite", Words: "NaN and Infinity"},
	{Rule: "run-together", Words: "documents run together on one line"},
}

// RepairableWords is what the rule fixes, as a person would list it, and whether it is a
// rule repairing follows at all.
func RepairableWords(rule string) (string, bool) {
	for _, fixable := range Repairable {
		if fixable.Rule == rule {
			return fixable.Words, true
		}
	}
	return "", false
}

// NotJSONError is text that is not JSON: an input error (errs.Is(err, errs.Input) holds,
// and errs.As gives its message). Repairable names the rules (Repairable) it breaks that
// repairing fixes, and Complete says whether that is all that is wrong, so repairing
// would give JSON.
type NotJSONError struct {
	Repairable []string
	Complete   bool
	input      *errs.Error
}

func newNotJSONError(message string, repairable []string, complete bool) *NotJSONError {
	return &NotJSONError{Repairable: repairable, Complete: complete, input: errs.Inputf("%s", message)}
}

// Error is the message: where the text stops being JSON.
func (e *NotJSONError) Error() string { return e.input.Message }

// Unwrap is the input error inside, which is what errs.As and errs.Is find.
func (e *NotJSONError) Unwrap() error { return e.input }

// AsNotJSON is the NotJSONError inside err, or nil.
func AsNotJSON(err error) *NotJSONError {
	var found *NotJSONError
	if errors.As(err, &found) {
		return found
	}
	return nil
}

// Parse is every document in text, read strictly, or with repair after fixing what it
// can, and the notes on them: each repair made, and a warning for each key given twice.
//
// A byte order mark is dropped either way. The error is a *NotJSONError saying where the
// text stops being JSON, or a plain input error when there is nothing to read.
func Parse(text string, repair bool) (Parsed, error) {
	given := []rune(strings.TrimPrefix(text, BOM))
	if isBlank(given) {
		return Parsed{}, errs.Inputf("the input is empty")
	}
	if repair {
		return parseRepaired(given)
	}
	return parseStrict(given)
}

// reader reads documents one after another, and notices a key given twice.
type reader struct {
	decoder  decoder
	position int
}

func newReader(text []rune) *reader {
	return &reader{decoder: decoder{text: text, refuseConstants: true}, position: skipSpace(text, 0)}
}

// more reports whether there is another document to read.
func (r *reader) more() bool {
	return r.position < len(r.decoder.text)
}

// next is the next document, and the offsets it starts and ends at.
func (r *reader) next() (any, int, int, *decodeError) {
	start := r.position
	value, end, failed := r.decoder.rawDecode(start)
	if failed != nil {
		return nil, 0, 0, failed
	}
	r.position = skipSpace(r.decoder.text, end)
	return value, start, end, nil
}

// duplicates reports whether any object read so far gave a key twice.
func (r *reader) duplicates() bool {
	return r.decoder.duplicates
}

func parseStrict(text []rune) (Parsed, error) {
	reading := newReader(text)
	documents := []any{}
	previousEnd := -1
	for reading.more() {
		value, start, end, failed := reading.next()
		if failed != nil {
			return Parsed{}, strictError(text, failed)
		}
		if previousEnd >= 0 && !slices.Contains(text[previousEnd:start], '\n') {
			return Parsed{}, runTogether(text, start)
		}
		documents = append(documents, value)
		previousEnd = end
	}
	notes := []Note{}
	if reading.duplicates() {
		notes = newWalk(text).keyNotes(true)
	}
	return Parsed{Documents: documents, Notes: notes}, nil
}

func parseRepaired(text []rune) (Parsed, error) {
	walked := newWalk(text)
	reading := newReader(walked.text())
	documents := []any{}
	for reading.more() {
		value, _, _, failed := reading.next()
		if failed != nil {
			return Parsed{}, repairedError(walked, failed)
		}
		documents = append(documents, value)
	}
	notes := make([]Note, 0, len(walked.repairs))
	for _, repair := range walked.repairs {
		notes = append(notes, repair.fixed())
	}
	if reading.duplicates() {
		notes = append(notes, walked.keyNotes(true)...)
	}
	return Parsed{Documents: documents, Notes: notes}, nil
}

// repairedError is what stops the repaired text being JSON, placed where it was in the
// text as given.
func repairedError(walked *walk, failed *decodeError) *NotJSONError {
	line, column := walked.original(failed.position)
	where := fmt.Sprintf(" at line %d, column %d", line, column)
	if failed.constant {
		// Python raises its own _Constant here, uncaught: this says what strict reading
		// says of a number JSON cannot hold.
		where += ", which JSON cannot hold"
	}
	return newNotJSONError("not JSON, even repaired: "+failed.message+where, []string{}, false)
}

// decodeProblems is where the text is still not JSON once repaired: what repairing
// cannot fix.
func decodeProblems(walked *walk) []Note {
	reading := newReader(walked.text())
	for reading.more() {
		_, _, _, failed := reading.next()
		if failed != nil {
			line, column := walked.original(failed.position)
			return []Note{{
				Line: line, Column: column, Severity: "error", Rule: "not-json",
				Message: "not JSON: " + failed.said(),
			}}
		}
	}
	return nil
}

// strictError is why strict reading stopped, as an error that says what repairing would
// fix.
func strictError(text []rune, failed *decodeError) *NotJSONError {
	if failed.constant {
		return nonFiniteError(text, failed.message)
	}
	line, column := newLines(text).at(failed.position)
	message := fmt.Sprintf("not JSON: %s at line %d, column %d", failed.message, line, column)
	return notJSONError(message, newWalk(text))
}

// notJSONError is message as an error that says what repairing would fix, and whether
// that is all.
func notJSONError(message string, walked *walk) *NotJSONError {
	repairable := walked.rules()
	complete := len(repairable) > 0 && len(decodeProblems(walked)) == 0
	return newNotJSONError(message, repairable, complete)
}

func runTogether(text []rune, start int) *NotJSONError {
	line, column := newLines(text).at(start)
	message := fmt.Sprintf(
		"not JSON: a second document starts at line %d, column %d, on the line the one before it ended",
		line, column,
	)
	return notJSONError(message, newWalk(text))
}

func nonFiniteError(text []rune, name string) *NotJSONError {
	walked := newWalk(text)
	where := ""
	for _, repair := range walked.repairs {
		if repair.rule == "non-finite" {
			where = fmt.Sprintf(" at line %d, column %d", repair.line, repair.column)
			break
		}
	}
	return notJSONError("not JSON: "+name+where+", which JSON cannot hold", walked)
}

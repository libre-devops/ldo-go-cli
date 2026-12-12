package jsontext

import (
	"sort"
	"strings"
)

// Check is what is wrong with text as JSON, in order: errors where it is not JSON (most
// of which repairing fixes), warnings where it is, but a reader may lose or refuse part
// of it, and with a schema, what each document of valid JSON breaks of it. It is empty
// when there is nothing to say; schema may be nil.
func Check(text string, schema Checker) []Note {
	notes := []Note{}
	if strings.HasPrefix(text, BOM) {
		notes = append(notes, Note{
			Line: 1, Column: 1, Severity: "warning", Rule: "byte-order-mark",
			Message: "a byte order mark: Python's json and Go's encoding/json refuse it",
		})
	}
	given := []rune(strings.TrimPrefix(text, BOM))
	if isBlank(given) {
		return append(notes, Note{
			Line: 1, Column: 1, Severity: "error", Rule: "not-json",
			Message: "no JSON at all: the text is empty",
		})
	}
	walked := newWalk(given)
	for _, repair := range walked.repairs {
		notes = append(notes, repair.problem())
	}
	notes = append(notes, decodeProblems(walked)...)
	notes = append(notes, walked.keyNotes(false)...)
	if schema != nil && !hasError(notes) {
		notes = append(notes, schemaNotes(schema, given, walked)...)
	}
	sort.SliceStable(notes, func(first, second int) bool {
		if notes[first].Line != notes[second].Line {
			return notes[first].Line < notes[second].Line
		}
		return notes[first].Column < notes[second].Column
	})
	return notes
}

func hasError(notes []Note) bool {
	for _, note := range notes {
		if note.Severity == "error" {
			return true
		}
	}
	return false
}

// schemaNotes is what each document of valid JSON breaks of schema, each problem placed
// at the key or value at fault.
func schemaNotes(schema Checker, text []rune, walked *walk) []Note {
	found, err := findPlaces(walked.tokens, walked.lines)
	if err != nil {
		return nil
	}
	parsed, err := parseStrict(text)
	if err != nil {
		return nil
	}
	notes := []Note{}
	for number, document := range parsed.Documents {
		for _, problem := range schema.Check(document) {
			at, ok := found[placeKey(number, problem.Path)]
			if !ok {
				// Python raises KeyError for a path the document has not got, which a
				// schema never gives: the problem is kept, at the document itself.
				at = found[placeKey(number, nil)]
			}
			offset := at.value
			if problem.Key {
				offset = at.key
			}
			line, column := walked.lines.at(offset)
			notes = append(notes, Note{
				Line: line, Column: column, Severity: problem.Severity, Rule: problem.Rule,
				Message: problem.Message,
			})
		}
	}
	return notes
}

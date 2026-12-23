package detections

// What xdr detections check finds in one rule or hunt file, each problem placed at its
// line and column in the file.
//
// Two checks read a file's query: a continuous rule's (frequency PT0S) against the limits
// Defender runs it within (ContinuousProblems), and, given Defender's lists of action
// types, each ActionType value any query compares (ActionTypeProblems). A hunt has no
// frequency, so only the second applies to it.
//
// So:
//
//	listed, err := ReadActionTypes(paths)
//	found := CheckFile("rules/endpoint/x.yaml", listed)
//	found.Continuous, found.Notes

import (
	"errors"
	"fmt"
	"sort"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const (
	// RuleFileRule is the rule of a note saying a file could not be read.
	RuleFileRule = "rule-file"
	// RuleQueryRule is the rule of a note saying a continuous rule has no query.
	RuleQueryRule = "rule-query"

	emptyInput = "the input is empty"
)

// RuleCheck is what checking one file found: whether it runs continuously, and each
// problem, at its line and column in the file; and what the file holds, empty when it
// could not be read.
type RuleCheck struct {
	Path       string
	Continuous bool
	Notes      []jsontext.Note
	Spec       yamltext.Ordered
}

// CheckFile checks the rule or hunt file path: when it runs continuously, its query
// against the limits, and with listed (nil for none), the action types its query compares.
// A file that cannot be read as YAML is one problem.
func CheckFile(path string, listed ActionTypes) RuleCheck {
	path = pathlib.Text(path)
	check := RuleCheck{Path: path, Notes: []jsontext.Note{}, Spec: yamltext.Ordered{}}
	file, err := textfiles.Read(path)
	if err != nil {
		check.Notes = append(check.Notes, errorNote(RuleFileRule, err.Error()))
		return check
	}
	scanned := yamlreader.Scan(file.Text)
	if scanned.Err != nil || scanned.Places == nil {
		check.Notes = append(check.Notes, YAMLNote(scanned.Err))
		return check
	}
	if len(scanned.Documents) > 0 {
		check.Spec = mapping(scanned.Documents[0])
	}
	running := IsContinuous(valueOf(check.Spec, "frequency"))
	if !running && listed == nil {
		return check
	}
	query, _ := valueOf(check.Spec, "query").(string)
	if trimSpace(query) == "" {
		if running {
			line, column := scanned.Places.At(0, value.Path{"frequency"}, true)
			check.Continuous = true
			check.Notes = append(check.Notes, jsontext.Note{
				Line: line, Column: column, Severity: "error", Rule: RuleQueryRule,
				Message: "the rule runs continuously, and has no query to check",
			})
		}
		return check
	}
	check.Continuous = running
	notes := []jsontext.Note{}
	if running {
		notes = ContinuousProblems(query)
	}
	if listed != nil {
		notes = append(notes, ActionTypeProblems(query, listed)...)
		sort.SliceStable(notes, func(first, second int) bool { return before(notes[first], notes[second]) })
	}
	line, column := scanned.Places.At(0, value.Path{"query"}, false)
	source := SourceOf(path, file.Text, line, column, query)
	for _, note := range notes {
		check.Notes = append(check.Notes, PlacedInFile(source, query, note))
	}
	return check
}

// before reports whether first is placed before second.
func before(first, second jsontext.Note) bool {
	if first.Line != second.Line {
		return first.Line < second.Line
	}
	return first.Column < second.Column
}

// errorNote is an error at the start of a file.
func errorNote(rule, message string) jsontext.Note {
	return jsontext.Note{Line: 1, Column: 1, Severity: "error", Rule: rule, Message: message}
}

// YAMLNote is why a file could not be read, where reading stopped, as yaml check says it.
func YAMLNote(err error) jsontext.Note {
	return notReadNote(RuleFileRule, err)
}

// notReadNote is why a file could not be read as YAML, as a note of rule.
func notReadNote(rule string, err error) jsontext.Note {
	var notYAML *yamlreader.NotYAMLError
	if errors.As(err, &notYAML) {
		message := notYAML.Detail
		if hint := notYAML.Hint(); hint != "" {
			message += " (" + hint + ")"
		}
		return jsontext.Note{Line: notYAML.Line, Column: notYAML.Column, Severity: "error", Rule: rule, Message: message}
	}
	if err == nil {
		return errorNote(rule, emptyInput)
	}
	return errorNote(rule, err.Error())
}

// PlacedInFile is note, placed in the query, placed in the file instead: exactly for a
// literal block, and otherwise at the query's start, saying where in the query.
func PlacedInFile(source QuerySource, query string, note jsontext.Note) jsontext.Note {
	if line, column, exact := source.Place(query, note.Line, note.Column); exact {
		note.Line, note.Column = line, column
		return note
	}
	note.Message += fmt.Sprintf(" (line %d, position %d of the query)", note.Line, note.Column)
	note.Line, note.Column = source.Line, source.Column
	return note
}

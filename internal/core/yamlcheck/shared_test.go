package yamlcheck

import (
	"fmt"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// Every case in fakes/sharedcases' yaml-check.json, which the Python ldo's
// core.yaml_check and LibreDevOpsHelpers' Test-LdoYaml meet too. (The cases with a schema,
// json-schema.json, are run through Check by core/jsonschema's tests.)

// writtenNotes is notes as a case lists them, one to a line.
func writtenNotes(notes []jsontext.Note) string {
	lines := make([]string, len(notes))
	for index, note := range notes {
		lines[index] = fmt.Sprintf("[%d, %d, %q, %q, %q]", note.Line, note.Column, note.Severity, note.Rule, note.Message)
	}
	return strings.Join(lines, "\n")
}

// caseNotes is the notes a case expects.
func caseNotes(t *testing.T, item yamltext.Ordered) []jsontext.Note {
	t.Helper()
	held, _ := item.Get("notes")
	listed, _ := held.([]any)
	notes := make([]jsontext.Note, len(listed))
	for index, each := range listed {
		parts, _ := each.([]any)
		if len(parts) != 5 {
			t.Fatalf("a note that is not [line, column, severity, rule, message]: %v", each)
		}
		line, _ := value.Int(parts[0])
		column, _ := value.Int(parts[1])
		notes[index] = jsontext.Note{
			Line: line, Column: column, Severity: parts[2].(string), Rule: parts[3].(string),
			Message: parts[4].(string),
		}
	}
	return notes
}

func TestSharedCases(t *testing.T) {
	cases := sharedcases.Cases(t, "yaml-check")
	if len(cases) != 25 {
		t.Errorf("%d cases, where the Python's file holds 25", len(cases))
	}
	for _, item := range cases {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			notes := Check(sharedcases.Text(item, "text"), nil)
			if got, want := writtenNotes(notes), writtenNotes(caseNotes(t, item)); got != want {
				t.Errorf("got the notes\n%s\nwant\n%s", got, want)
			}
		})
	}
}

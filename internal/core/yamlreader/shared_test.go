package yamlreader

import (
	"errors"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// Every case in fakes/sharedcases' yaml-read.json, which the Python ldo's reader and
// LibreDevOpsHelpers' meet too.

// sharedOutcome is what reading text gave, as a case says it: the error's rule, line and
// column (rule empty for a text with no document), or the documents and each note's
// line, column, severity and rule.
func sharedOutcome(text string) (documents []any, notes []any, refused yamltext.Ordered) {
	parsed, err := Parse(text)
	var notYAML *NotYAMLError
	switch {
	case errors.As(err, &notYAML):
		return nil, nil, yamltext.Ordered{
			{Key: "rule", Value: notYAML.Rule},
			{Key: "line", Value: notYAML.Line},
			{Key: "column", Value: notYAML.Column},
		}
	case err != nil:
		return nil, nil, yamltext.Ordered{{Key: "rule", Value: "empty"}}
	}
	notes = []any{}
	for _, note := range parsed.Notes {
		notes = append(notes, []any{note.Line, note.Column, note.Severity, note.Rule})
	}
	return parsed.Documents, notes, nil
}

func TestSharedCasesAreReadAsThePythonReadsThem(t *testing.T) {
	cases := sharedcases.Cases(t, "yaml-read")
	if len(cases) != 114 {
		t.Errorf("%d cases, where the Python's file holds 114", len(cases))
	}
	for _, item := range cases {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			documents, notes, refused := sharedOutcome(sharedcases.Text(item, "text"))
			if wanted, refuses := item.Get("error"); refuses {
				if refused == nil || !value.Same(refused, wanted) {
					t.Fatalf("got the error %v, want %v", refused, wanted)
				}
				return
			}
			if refused != nil {
				t.Fatalf("refused: %v", refused)
			}
			if wanted, _ := item.Get("notes"); !value.Same(notes, wanted) {
				t.Errorf("got the notes %v, want %v", notes, wanted)
			}
			if item.Has("written") {
				written := make([]string, len(documents))
				for index, document := range documents {
					written[index] = yamltext.Dumps(document, 2, nil)
				}
				if got, want := strings.Join(written, "---\n"), sharedcases.Text(item, "written"); got != want {
					t.Errorf("written:\n%s\nwant:\n%s", got, want)
				}
				return
			}
			wanted, _ := item.Get("documents")
			if got, want := sharedcases.TypedShape(documents), sharedcases.TypedShape(wanted); got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

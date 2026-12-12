package jsonschema_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlcheck"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// Every case in fakes/sharedcases' json-schema.json, which the Python ldo's
// core.json_schema and LibreDevOpsHelpers' Test-LdoYaml and Test-LdoJson -SchemaPath meet
// too: YAML through core/yamlcheck and JSON through core/jsontext's Check, as the Python's
// test runs them, and each also through the schema's own Check.

// sharedSchema is the schema a case names, as the file holds it, and the name itself.
func sharedSchema(t *testing.T, item yamltext.Ordered) (any, string) {
	t.Helper()
	held, _ := sharedcases.File(t, "json-schema").Get("schemas")
	schemas, _ := held.(yamltext.Ordered)
	name := sharedcases.Text(item, "schema")
	document, there := schemas.Get(name)
	if !there {
		t.Fatalf("the case names a schema the file has not got: %s", name)
	}
	return document, name
}

// writtenNotes is notes as a case lists them, one to a line.
func writtenNotes(notes []jsontext.Note) string {
	lines := make([]string, len(notes))
	for index, note := range notes {
		lines[index] = fmt.Sprintf("[%d, %d, %q, %q, %q]", note.Line, note.Column, note.Severity, note.Rule, note.Message)
	}
	return strings.Join(lines, "\n")
}

// wantedNotes is the notes a case expects, written as writtenNotes writes them.
func wantedNotes(t *testing.T, item yamltext.Ordered) string {
	t.Helper()
	return writtenNotes(caseNotes(t, item))
}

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

// schemaProblems is what a schema's own Check gives for each document, as the notes hold
// it but without a place, in an order of their own.
func schemaProblems(schema *jsonschema.Schema, documents []any) []string {
	found := []string{}
	for _, document := range documents {
		for _, problem := range schema.Check(document) {
			found = append(found, problem.Severity+" "+problem.Rule+" "+problem.Message)
		}
	}
	slices.Sort(found)
	return found
}

// schemaNotes is the notes a case expects of the schema, as schemaProblems gives them.
func schemaNotes(t *testing.T, item yamltext.Ordered) []string {
	t.Helper()
	found := []string{}
	for _, note := range caseNotes(t, item) {
		if strings.HasPrefix(note.Rule, "schema-") {
			found = append(found, note.Severity+" "+note.Rule+" "+note.Message)
		}
	}
	slices.Sort(found)
	return found
}

func TestSharedCasesAreCheckedAsThePythonChecksThem(t *testing.T) {
	cases := sharedcases.Cases(t, "json-schema")
	if len(cases) != 56 {
		t.Errorf("%d cases, where the Python's file holds 56", len(cases))
	}
	for _, item := range cases {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			document, name := sharedSchema(t, item)
			schema, err := jsonschema.New(document, name)
			if item.Has("refused") {
				sharedRefusal(t, item, err)
				return
			}
			if err != nil {
				t.Fatalf("the schema is refused: %v", err)
			}
			var notes []jsontext.Note
			var documents []any
			if item.Has("yaml") {
				text := sharedcases.Text(item, "yaml")
				notes = yamlcheck.Check(text, schema)
				if parsed, err := yamlreader.Parse(text); err == nil {
					documents = parsed.Documents
				}
			} else {
				text := sharedcases.Text(item, "json")
				notes = jsontext.Check(text, schema)
				if parsed, err := jsontext.Parse(text, false); err == nil {
					documents = parsed.Documents
				}
			}
			if got, want := writtenNotes(notes), wantedNotes(t, item); got != want {
				t.Errorf("got the notes\n%s\nwant\n%s", got, want)
			}
			if got, want := schemaProblems(schema, documents), schemaNotes(t, item); !slices.Equal(got, want) {
				t.Errorf("the schema's own check gives\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

func sharedRefusal(t *testing.T, item yamltext.Ordered, err error) {
	t.Helper()
	if !errs.Is(err, errs.Input) {
		t.Fatalf("got %v, want an Input error", err)
	}
	if got, want := err.Error(), sharedcases.Text(item, "refused"); got != want {
		t.Errorf("refused with\n%s\nwant\n%s", got, want)
	}
	if got, want := errs.HintOf(err), sharedcases.Text(item, "hint"); got != want {
		t.Errorf("the hint is\n%s\nwant\n%s", got, want)
	}
}

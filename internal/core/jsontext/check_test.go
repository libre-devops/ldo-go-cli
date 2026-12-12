package jsontext

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

func TestCleanJSONHasNothingToCheck(t *testing.T) {
	notes := Check("{\"a\": [1, 2], \"b\": {\"c\": null}}\n{\"d\": 1}", nil)
	if notes == nil || len(notes) != 0 {
		t.Errorf("got %#v, want an empty list", notes)
	}
}

func TestCheckFindsWhatStopsItBeingJSONAndWhatReadersLoseInOrder(t *testing.T) {
	text := BOM + "{\n  'a': 1, // why\n  \"a\": 2, \"A\": 3,\n  \"n\": NaN,\n  \"x\": oops\n}"
	notes := Check(text, nil)
	want := []Note{
		{1, 1, "warning", "byte-order-mark", "a byte order mark: Python's json and Go's encoding/json refuse it"},
		{2, 3, "error", "single-quote", "a single-quoted string: JSON strings take double quotes"},
		{2, 11, "error", "comment", "a comment: JSON has none"},
		{3, 3, "warning", "duplicate-key", `the key "a" again (first at line 2, column 3): a reader keeps one, most often the last, and says nothing`},
		{3, 11, "warning", "case-only-key", `the key "A" differs from "a" (at line 2, column 3) only in case: PowerShell's ConvertFrom-Json refuses that`},
		{4, 8, "error", "non-finite", "NaN, which JSON cannot hold"},
		{5, 8, "error", "not-json", "not JSON: Expecting value"},
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("got  %v\nwant %v", notes, want)
	}
}

func TestEachRepairIsSaidAsAProblem(t *testing.T) {
	notes := Check("{a: True, 'b': [1,], c: Infinity} 2 /* done */", nil)
	want := []Note{
		{1, 2, "error", "bare-key", "the key a is unquoted"},
		{1, 5, "error", "literal", "True is not JSON, which writes true"},
		{1, 11, "error", "single-quote", "a single-quoted string: JSON strings take double quotes"},
		{1, 18, "error", "trailing-comma", "a trailing comma"},
		{1, 22, "error", "bare-key", "the key c is unquoted"},
		{1, 25, "error", "non-finite", "Infinity, which JSON cannot hold"},
		{1, 35, "error", "run-together", "a second document on the line the one before it ended"},
		{1, 37, "error", "comment", "a comment: JSON has none"},
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("got  %v\nwant %v", notes, want)
	}
}

func TestKeysInDifferentObjectsOrInArraysAreNotDuplicates(t *testing.T) {
	text := `{"a": {"x": 1}, "b": {"x": 2}, "c": [{"x": 3}, {"x": 4}], "d": ["x", "x"]}`
	if notes := Check(text, nil); len(notes) != 0 {
		t.Errorf("got %v", notes)
	}
}

// Keys differ only in case when Python's str.casefold makes them the same, which is more
// than lower-casing: the sharp s is ss, and a ligature its letters.
func TestKeysThatDifferOnlyInCaseAreFoundAsPythonFoldsThem(t *testing.T) {
	notes := Check("{\"stra\u00dfe\": 1, \"STRASSE\": 2, \"\ufb01n\": 3, \"FIN\": 4, \"fin\": 5, \"FIN\": 6}", nil)
	want := []Note{
		{1, 15, "warning", "case-only-key", "the key \"STRASSE\" differs from \"stra\u00dfe\" (at line 1, column 2) only in case: PowerShell's ConvertFrom-Json refuses that"},
		{1, 38, "warning", "case-only-key", "the key \"FIN\" differs from \"\ufb01n\" (at line 1, column 29) only in case: PowerShell's ConvertFrom-Json refuses that"},
		{1, 48, "warning", "case-only-key", "the key \"fin\" differs from \"\ufb01n\" (at line 1, column 29) only in case: PowerShell's ConvertFrom-Json refuses that"},
		{1, 58, "warning", "case-only-key", "the key \"FIN\" differs from \"\ufb01n\" (at line 1, column 29) only in case: PowerShell's ConvertFrom-Json refuses that"},
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("got  %v\nwant %v", notes, want)
	}
}

func TestAnEmptyTextIsAnErrorToCheck(t *testing.T) {
	want := []Note{{1, 1, "error", "not-json", "no JSON at all: the text is empty"}}
	if notes := Check("  ", nil); !reflect.DeepEqual(notes, want) {
		t.Errorf("got %v, want %v", notes, want)
	}
	notes := Check(BOM+" \n", nil)
	if got := rulesOf(notes); !reflect.DeepEqual(got, []string{"byte-order-mark", "not-json"}) {
		t.Errorf("got %v", notes)
	}
}

func TestUnbalancedBracketsAreNotJSONAndDoNotUpsetTheWalk(t *testing.T) {
	if got := rulesOf(Check(`{"a": 1}}`, nil)); !reflect.DeepEqual(got, []string{"not-json"}) {
		t.Errorf("got %v", got)
	}
	if got := rulesOf(Check("]", nil)); !reflect.DeepEqual(got, []string{"not-json"}) {
		t.Errorf("got %v", got)
	}
}

// itemsNeedAnID stands for core/jsonschema's Schema, which cannot be imported here: it
// is the schema {"items": {"type": "object", "required": ["id"]}}, and says of a
// document what that schema says, in its words.
type itemsNeedAnID struct{}

func (itemsNeedAnID) Check(document any) []Problem {
	items, _ := document.([]any)
	problems := []Problem{}
	for index, item := range items {
		object, isObject := item.(yamltext.Ordered)
		switch {
		case !isObject:
			problems = append(problems, Problem{
				Path: value.Path{index}, Severity: "error", Rule: "schema-type",
				Message: fmt.Sprintf("[%d]: should be a map, but is the number %s", index, typed(item)[1:]),
			})
		case !object.Has("id"):
			problems = append(problems, Problem{
				Path: value.Path{index}, Key: true, Severity: "error", Rule: "schema-required",
				Message: fmt.Sprintf("[%d]: has no id, which it needs", index),
			})
		}
	}
	return problems
}

func TestASchemaChecksEachDocumentOfValidJSONPlacingEachProblem(t *testing.T) {
	text := "[\n  {},\n  {\"id\": 1, \"x\": [[], {\"y\": {}}]},\n  5\n]\n\"top\"\n"
	want := []Note{
		{2, 3, "error", "schema-required", "[0]: has no id, which it needs"},
		{4, 3, "error", "schema-type", "[2]: should be a map, but is the number 5"},
	}
	if notes := Check(text, itemsNeedAnID{}); !reflect.DeepEqual(notes, want) {
		t.Errorf("got  %v\nwant %v", notes, want)
	}
	// Text that is not JSON is not checked against the schema at all.
	want = []Note{{1, 4, "error", "trailing-comma", "a trailing comma"}}
	if notes := Check("[{},]", itemsNeedAnID{}); !reflect.DeepEqual(notes, want) {
		t.Errorf("got  %v\nwant %v", notes, want)
	}
}

// says is a schema that says the same problems of every document.
type says []Problem

func (s says) Check(any) []Problem { return s }

func TestASchemaProblemIsPlacedAtItsKeyOrItsValueInItsDocument(t *testing.T) {
	text := BOM + "{\"a\": 1,\n \"b\u00e9\": {\"c\": [10, 20]}}\n\n{\n  \"a\": 2, \"b\u00e9\": {\"c\": [30,\n    40]}}\n"
	schema := says{
		{Path: value.Path{"b\u00e9", "c", 1}, Severity: "error", Rule: "schema-enum", Message: "at the value"},
		{Path: value.Path{"b\u00e9", "c"}, Key: true, Severity: "warning", Rule: "schema-deprecated", Message: "at the key"},
		{Path: value.Path{}, Severity: "error", Rule: "schema-type", Message: "at the document"},
		{Path: value.Path{"a"}, Severity: "error", Rule: "schema-const", Message: "at a"},
	}
	want := []Note{
		{1, 1, "warning", "byte-order-mark", "a byte order mark: Python's json and Go's encoding/json refuse it"},
		{1, 1, "error", "schema-type", "at the document"},
		{1, 7, "error", "schema-const", "at a"},
		{2, 9, "warning", "schema-deprecated", "at the key"},
		{2, 19, "error", "schema-enum", "at the value"},
		{4, 1, "error", "schema-type", "at the document"},
		{5, 8, "error", "schema-const", "at a"},
		{5, 18, "warning", "schema-deprecated", "at the key"},
		{6, 5, "error", "schema-enum", "at the value"},
	}
	if notes := Check(text, schema); !reflect.DeepEqual(notes, want) {
		t.Errorf("got  %v\nwant %v", notes, want)
	}
}

// A warning does not stop the schema being checked: only an error does.
func TestASchemaIsCheckedDespiteWarnings(t *testing.T) {
	schema := says{{Path: value.Path{"a"}, Severity: "error", Rule: "schema-type", Message: "the last a"}}
	notes := Check(`{"a": 1, "A": 2, "a": 3}`, schema)
	want := []placed{{1, 10, "case-only-key"}, {1, 18, "duplicate-key"}, {1, 23, "schema-type"}}
	if !reflect.DeepEqual(placedRules(notes), want) {
		t.Errorf("got %v, want %v", notes, want)
	}
}

// A path the document has not got is a KeyError in the Python, which no schema raises:
// here the problem is kept, at the document it is said of.
func TestASchemaProblemWithAPathTheDocumentLacksIsPlacedAtTheDocument(t *testing.T) {
	schema := says{{Path: value.Path{"missing", 3}, Key: true, Severity: "error", Rule: "schema-required", Message: "nowhere"}}
	want := []Note{{2, 2, "error", "schema-required", "nowhere"}, {3, 1, "error", "schema-required", "nowhere"}}
	if notes := Check("\n [1]\n{}", schema); !reflect.DeepEqual(notes, want) {
		t.Errorf("got %v, want %v", notes, want)
	}
}

// Notes on one line and column keep the order they were found in: the repairs, what is
// still not JSON, then the keys.
func TestNotesAtOnePlaceKeepTheirOrder(t *testing.T) {
	notes := Check("{a: 1, 'a': 2}}", nil)
	want := []placed{{1, 2, "bare-key"}, {1, 8, "single-quote"}, {1, 8, "duplicate-key"}, {1, 15, "not-json"}}
	if !reflect.DeepEqual(placedRules(notes), want) {
		t.Errorf("got %v, want %v", notes, want)
	}
	if !strings.HasPrefix(notes[2].Message, `the key "a" again (first at line 1, column 2)`) {
		t.Error(notes[2].Message)
	}
}

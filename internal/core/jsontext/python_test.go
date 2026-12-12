package jsontext

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// pythonCases is testdata/python.json: what the Python ldo's core.json_text gives for
// each text, written by testdata/python.py.
type pythonCases struct {
	Cases []pythonCase `json:"cases"`
}

type pythonCase struct {
	Text     string          `json:"text"`
	Strict   pythonParsed    `json:"strict"`
	Repaired pythonParsed    `json:"repaired"`
	Check    json.RawMessage `json:"check"`
	Schema   string          `json:"schema"`
	Places   *pythonPlaces   `json:"places"`
	Expanded pythonExpanded  `json:"expanded"`
}

// pythonParsed is what parse gave: documents and notes, an error, or with Crash an
// exception the Python does not mean to raise.
type pythonParsed struct {
	Documents  []string `json:"documents"`
	Notes      [][]any  `json:"notes"`
	Error      *string  `json:"error"`
	Empty      bool     `json:"empty"`
	Repairable []string `json:"repairable"`
	Complete   bool     `json:"complete"`
	Crash      string   `json:"crash"`
}

// pythonPlaces is every key's and value's place: each one found is the document's number,
// the path, and the line and column of the key and of the value.
type pythonPlaces struct {
	Found []pythonPlace `json:"found"`
	Error bool          `json:"error"`
	Crash string        `json:"crash"`
}

type pythonPlace struct {
	document int
	path     value.Path
	at       []int
}

// UnmarshalJSON reads [document, path, line, column, line, column], keeping a step of the
// path that is a number as the whole number it is, however big.
func (p *pythonPlace) UnmarshalJSON(data []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	if len(parts) != 6 {
		return fmt.Errorf("a place has 6 parts, not %d", len(parts))
	}
	if err := json.Unmarshal(parts[0], &p.document); err != nil {
		return err
	}
	var steps []json.RawMessage
	if err := json.Unmarshal(parts[1], &steps); err != nil {
		return err
	}
	p.path = value.Path{}
	for _, step := range steps {
		var key string
		var index int
		if json.Unmarshal(step, &key) == nil {
			p.path = p.path.With(key)
		} else if err := json.Unmarshal(step, &index); err == nil {
			p.path = p.path.With(index)
		} else {
			return err
		}
	}
	p.at = make([]int, 4)
	for index := range p.at {
		if err := json.Unmarshal(parts[index+2], &p.at[index]); err != nil {
			return err
		}
	}
	return nil
}

type pythonExpanded struct {
	Value string `json:"value"`
	Count int    `json:"count"`
	Crash string `json:"crash"`
}

func readPythonCases(t *testing.T, path string) []pythonCase {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file pythonCases
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatalf("%s has no cases", path)
	}
	return file.Cases
}

// typed is a document with its types kept, as testdata/python.py writes one.
func typed(document any) string {
	switch held := document.(type) {
	case nil:
		return "null"
	case bool:
		return fmt.Sprint(held)
	case json.Number:
		return "i" + held.String()
	case float64:
		return "f" + Float(held)
	case string:
		return Quote(held)
	case []any:
		items := make([]string, len(held))
		for index, item := range held {
			items[index] = typed(item)
		}
		return "[" + strings.Join(items, ",") + "]"
	case yamltext.Ordered:
		pairs := make([]string, len(held))
		for index, pair := range held {
			pairs[index] = Quote(pair.Key) + ":" + typed(pair.Value)
		}
		return "{" + strings.Join(pairs, ",") + "}"
	}
	return fmt.Sprintf("?%T", document)
}

func typedAll(documents []any) []string {
	written := make([]string, len(documents))
	for index, document := range documents {
		written[index] = typed(document)
	}
	return written
}

// noteRows is notes as the Python cases write them: line, column, severity, rule and
// message.
func noteRows(notes []Note) [][]any {
	rows := make([][]any, len(notes))
	for index, note := range notes {
		rows[index] = []any{float64(note.Line), float64(note.Column), note.Severity, note.Rule, note.Message}
	}
	return rows
}

func sameRows(got, want [][]any) bool {
	return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
}

// Every text reads, repairs, checks, places and expands as the Python does, in full:
// documents with their types, every message, line and column.
func TestItDoesWhatThePythonDoes(t *testing.T) {
	cases := readPythonCases(t, "testdata/python.json")
	// A longer run, of generated texts: see testdata/python.py.
	if more := os.Getenv("JSONTEXT_PYTHON_CASES"); more != "" {
		cases = append(cases, readPythonCases(t, more)...)
	}
	for number, found := range cases {
		t.Run(fmt.Sprintf("%d", number), func(t *testing.T) {
			comparePython(t, found)
		})
	}
}

func comparePython(t *testing.T, found pythonCase) {
	t.Helper()
	compareParsed(t, "strict", found.Text, false, found.Strict)
	compareParsed(t, "repaired", found.Text, true, found.Repaired)
	compareChecked(t, found)
	compareSchema(t, found)
	comparePlaces(t, found)
	compareExpanded(t, found)
	if t.Failed() {
		t.Logf("text: %q", found.Text)
	}
}

func compareParsed(t *testing.T, name, text string, repair bool, want pythonParsed) {
	t.Helper()
	parsed, err := Parse(text, repair)
	switch {
	case want.Crash != "":
		// The Python raises what it does not mean to, and a person sees a traceback. A
		// number JSON cannot hold is an error here; the rest (nesting too deep for
		// CPython, a whole number too long for its int) the tests of each pin.
		if err == nil && strings.HasPrefix(want.Crash, "_Constant") {
			t.Errorf("%s: the Python raises %s, and this read %v", name, want.Crash, typedAll(parsed.Documents))
		}
	case want.Error != nil:
		compareError(t, name, err, want)
	case err != nil:
		t.Errorf("%s: %v, where the Python reads %v", name, err, want.Documents)
	default:
		if got := typedAll(parsed.Documents); !reflect.DeepEqual(got, want.Documents) {
			t.Errorf("%s documents:\ngot  %v\nwant %v", name, got, want.Documents)
		}
		if got := noteRows(parsed.Notes); !sameRows(got, want.Notes) {
			t.Errorf("%s notes:\ngot  %v\nwant %v", name, got, want.Notes)
		}
	}
}

func compareError(t *testing.T, name string, err error, want pythonParsed) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: no error, where the Python says %q", name, *want.Error)
		return
	}
	if err.Error() != *want.Error {
		t.Errorf("%s error:\ngot  %q\nwant %q", name, err.Error(), *want.Error)
	}
	notJSON := AsNotJSON(err)
	if want.Empty {
		if notJSON != nil {
			t.Errorf("%s: an empty text is a plain input error, not %T", name, err)
		}
		return
	}
	if notJSON == nil {
		t.Errorf("%s: %T is not a NotJSONError", name, err)
		return
	}
	if !sameStrings(notJSON.Repairable, want.Repairable) || notJSON.Complete != want.Complete {
		t.Errorf("%s: repairable %v complete %v, want %v %v", name, notJSON.Repairable, notJSON.Complete, want.Repairable, want.Complete)
	}
}

func sameStrings(got, want []string) bool {
	return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
}

func compareChecked(t *testing.T, found pythonCase) {
	t.Helper()
	got := noteRows(Check(found.Text, nil))
	if strings.HasPrefix(string(found.Check), "{") {
		// The Python raises what it does not mean to: a _Constant is a not-json note here.
		if strings.Contains(string(found.Check), "_Constant") && !strings.Contains(fmt.Sprint(got), "not-json") {
			t.Errorf("check: the Python raises %s, and this says %v", found.Check, got)
		}
		return
	}
	var want [][]any
	if err := json.Unmarshal(found.Check, &want); err != nil {
		t.Fatal(err)
	}
	if !sameRows(got, want) {
		t.Errorf("check:\ngot  %v\nwant %v", got, want)
	}
}

// everyPlace stands for a schema: it says something of every value of a document, and
// of every key, so that Check has to place each one. testdata/python.py has its twin.
type everyPlace struct{}

func (everyPlace) Check(document any) []Problem {
	problems := []Problem{}
	var visit func(path value.Path, held any)
	visit = func(path value.Path, held any) {
		said := Dumps([]any(path), 0)
		problems = append(problems,
			Problem{Path: path, Severity: "error", Rule: "value", Message: said},
			Problem{Path: path, Key: true, Severity: "warning", Rule: "key", Message: said},
		)
		switch inside := held.(type) {
		case yamltext.Ordered:
			for _, pair := range inside {
				visit(path.With(pair.Key), pair.Value)
			}
		case []any:
			for index, item := range inside {
				visit(path.With(index), item)
			}
		}
	}
	visit(value.Path{}, document)
	return problems
}

// compareSchema checks text against a schema that has something to say of every key and
// value, and compares where Check places each with where the Python does.
func compareSchema(t *testing.T, found pythonCase) {
	t.Helper()
	if found.Schema == "" {
		return // not JSON, so no schema is asked
	}
	var written strings.Builder
	for _, note := range Check(found.Text, everyPlace{}) {
		fmt.Fprintf(&written, "%d:%d:%s:%s:%s\n", note.Line, note.Column, note.Severity, note.Rule, note.Message)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256([]byte(written.String()))); got != found.Schema {
		t.Errorf("check with a schema: these notes are not the Python's:\n%s", written.String())
	}
}

func comparePlaces(t *testing.T, found pythonCase) {
	t.Helper()
	if found.Places == nil {
		return // not asked of the Python: a text nested too deep for it to list
	}
	places, err := NewPlaces(found.Text)
	if found.Places.Error || found.Places.Crash != "" {
		// A ValueError in the Python, or an IndexError it does not mean to raise.
		if err == nil {
			t.Errorf("places: no error, where the Python raises %v %s", found.Places.Error, found.Places.Crash)
		}
		return
	}
	if err != nil {
		t.Errorf("places: %v, where the Python finds %v", err, found.Places.Found)
		return
	}
	if len(places.found) != len(found.Places.Found) {
		t.Errorf("places: %d found, want %d", len(places.found), len(found.Places.Found))
	}
	for _, want := range found.Places.Found {
		keyLine, keyColumn, keyFound := places.At(want.path, true, want.document)
		line, column, valueFound := places.At(want.path, false, want.document)
		got := []int{keyLine, keyColumn, line, column}
		if !keyFound || !valueFound || !reflect.DeepEqual(got, want.at) {
			t.Errorf("places: document %d path %v is at %v, want %v", want.document, want.path, got, want.at)
		}
	}
}

func compareExpanded(t *testing.T, found pythonCase) {
	t.Helper()
	if found.Expanded.Crash != "" {
		return
	}
	expanded, count := Expand([]any{found.Text})
	if got := typed(expanded); got != found.Expanded.Value || count != found.Expanded.Count {
		t.Errorf("expanded:\ngot  %d %s\nwant %d %s", count, got, found.Expanded.Count, found.Expanded.Value)
	}
}

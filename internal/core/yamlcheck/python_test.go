package yamlcheck

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// What the Python ldo's core.yaml_check gave, written by testdata/python.py into
// testdata/python.json: YAML 1.1's numbers (with what PyYAML itself gave), Terraform's
// dates and booleans, and the notes for many YAML texts, alone and with a schema. This
// package is held to all of it.

type pythonFile struct {
	Numbers     []pythonNumber `json:"numbers"`
	MoreNumbers []pythonNumber `json:"more-numbers"`
	Dates       []pythonAnswer `json:"dates"`
	Booleans    []pythonAnswer `json:"booleans"`
	Checks      []pythonCheck  `json:"checks"`
	Schemas     []pythonSchema `json:"schemas"`
}

// pythonNumber is a text, what PyYAML made of it and what yaml11_number did: each "i" and
// a whole number's digits, "f" and a float as Python writes one, or nil for no number.
type pythonNumber struct {
	text   string
	pyyaml *string
	ldo    *string
}

func (n *pythonNumber) UnmarshalJSON(data []byte) error {
	return unmarshalParts(data, &n.text, &n.pyyaml, &n.ldo)
}

// pythonAnswer is a text and what a function made of it: a JSON value, null for nothing.
type pythonAnswer struct {
	text   string
	answer json.RawMessage
}

func (a *pythonAnswer) UnmarshalJSON(data []byte) error {
	return unmarshalParts(data, &a.text, &a.answer)
}

// pythonCheck is a text and check's notes for it.
type pythonCheck struct {
	text  string
	notes [][]any
}

func (c *pythonCheck) UnmarshalJSON(data []byte) error {
	return unmarshalParts(data, &c.text, &c.notes)
}

// pythonSchema is a schema and, unless the Python refuses it, texts checked against it:
// each the text, "yaml" or "json" for which check read it, and the notes.
type pythonSchema struct {
	Schema  string             `json:"schema"`
	Name    string             `json:"name"`
	Refused string             `json:"refused"`
	Texts   []pythonSchemaText `json:"texts"`
}

type pythonSchemaText struct {
	text  string
	kind  string
	notes [][]any
}

func (c *pythonSchemaText) UnmarshalJSON(data []byte) error {
	return unmarshalParts(data, &c.text, &c.kind, &c.notes)
}

// unmarshalParts reads a JSON list into one target for each of its items.
func unmarshalParts(data []byte, targets ...any) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	if len(parts) != len(targets) {
		return strconv.ErrSyntax
	}
	for index, target := range targets {
		if err := json.Unmarshal(parts[index], target); err != nil {
			return err
		}
	}
	return nil
}

func readPythonFile(t *testing.T, path string) pythonFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file pythonFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	return file
}

// pythonFiles is testdata/python.json and each file YAMLCHECK_PYTHON_CASES names (with
// commas between them), for a longer comparison than the one kept here.
func pythonFiles(t *testing.T) []pythonFile {
	t.Helper()
	files := []pythonFile{readPythonFile(t, "testdata/python.json")}
	if len(files[0].Numbers) == 0 || len(files[0].Checks) == 0 || len(files[0].Schemas) == 0 {
		t.Fatal("testdata/python.json has no cases")
	}
	if more := os.Getenv("YAMLCHECK_PYTHON_CASES"); more != "" {
		for _, path := range strings.Split(more, ",") {
			files = append(files, readPythonFile(t, path))
		}
	}
	return files
}

// sameAsPython reports whether a number YAML11Number gave is the one the Python wrote:
// of the same type, and the same down to a float's sign.
func sameAsPython(number any, taken bool, python *string) bool {
	if python == nil {
		return !taken
	}
	if !taken {
		return false
	}
	switch found := number.(type) {
	case json.Number:
		return "i"+found.String() == *python
	case float64:
		wanted, err := strconv.ParseFloat(strings.TrimPrefix(*python, "f"), 64)
		if numeric, isRange := err.(*strconv.NumError); isRange && numeric.Err != strconv.ErrRange {
			return false
		}
		return strings.HasPrefix(*python, "f") && math.Float64bits(found) == math.Float64bits(wanted)
	}
	return false
}

func shownAnswer(python *string) string {
	if python == nil {
		return "no number"
	}
	if len(*python) > 60 {
		return (*python)[:60] + "..."
	}
	return *python
}

func TestMoreNumbersAreReadAsThePythonReadsThem(t *testing.T) {
	compared := 0
	for _, file := range pythonFiles(t) {
		for _, item := range append(append([]pythonNumber{}, file.Numbers...), file.MoreNumbers...) {
			compared++
			number, taken := YAML11Number(item.text)
			if !sameAsPython(number, taken, item.ldo) {
				t.Errorf("YAML11Number(%.60q) is %.60v (%v), not %s", item.text, number, taken, shownAnswer(item.ldo))
			}
		}
	}
	if compared < 3100 {
		t.Errorf("only %d numbers were compared", compared)
	}
}

func TestMoreDatesAreRewrittenAsThePythonRewritesThem(t *testing.T) {
	taken := 0
	for _, file := range pythonFiles(t) {
		for _, item := range file.Dates {
			var wanted *string
			if err := json.Unmarshal(item.answer, &wanted); err != nil {
				t.Fatal(err)
			}
			rewritten, found := TerraformDate(item.text)
			if found {
				taken++
			}
			if found != (wanted != nil) || (found && rewritten != *wanted) {
				t.Errorf("TerraformDate(%q) is %q (%v), not %s", item.text, rewritten, found, item.answer)
			}
		}
	}
	if taken < 50 {
		t.Errorf("only %d of the texts are dates", taken)
	}
}

func TestMoreWordsAreBooleansAsThePythonTakesThem(t *testing.T) {
	for _, file := range pythonFiles(t) {
		for _, item := range file.Booleans {
			var wanted *bool
			if err := json.Unmarshal(item.answer, &wanted); err != nil {
				t.Fatal(err)
			}
			truth, taken := TerraformBoolean(item.text)
			if taken != (wanted != nil) || (taken && truth != *wanted) {
				t.Errorf("TerraformBoolean(%q) is %v (%v), not %s", item.text, truth, taken, item.answer)
			}
		}
	}
}

// pythonNotes is notes as python.py wrote them, written as writtenNotes writes notes.
func pythonNotes(t *testing.T, notes [][]any) string {
	t.Helper()
	found := make([]jsontext.Note, len(notes))
	for index, note := range notes {
		if len(note) != 5 {
			t.Fatalf("a note that is not [line, column, severity, rule, message]: %v", note)
		}
		found[index] = jsontext.Note{
			Line: int(note[0].(float64)), Column: int(note[1].(float64)), Severity: note[2].(string),
			Rule: note[3].(string), Message: note[4].(string),
		}
	}
	return writtenNotes(found)
}

func short(text string) string {
	if len(text) > 400 {
		return text[:400] + "..."
	}
	return text
}

func TestTextsAreCheckedAsThePythonChecksThem(t *testing.T) {
	rules := map[string]int{}
	compared := 0
	for _, file := range pythonFiles(t) {
		for _, item := range file.Checks {
			compared++
			notes := Check(item.text, nil)
			for _, note := range notes {
				rules[note.Rule]++
			}
			if got, want := writtenNotes(notes), pythonNotes(t, item.notes); got != want {
				t.Errorf("the text\n%s\ngives the notes\n%s\nnot\n%s", short(item.text), short(got), short(want))
			}
		}
	}
	t.Logf("%d texts checked: %v", compared, rules)
	for _, rule := range []string{"boolean-word", "date", "number-form", "non-finite", "duplicate-key", "not-yaml", "empty", "tag", "number"} {
		if rules[rule] == 0 {
			t.Errorf("no text broke the rule %s", rule)
		}
	}
}

func TestTextsAreCheckedAgainstASchemaAsThePythonChecksThem(t *testing.T) {
	rules := map[string]int{}
	compared, refused := 0, 0
	for _, file := range pythonFiles(t) {
		for _, item := range file.Schemas {
			schema, err := jsonschema.FromText(item.Schema, item.Name)
			if item.Refused != "" {
				refused++
				if err == nil || err.Error() != item.Refused {
					t.Errorf("the schema %s is refused with %v, not %s", item.Name, err, item.Refused)
				}
				continue
			}
			if err != nil {
				t.Errorf("the schema %s is refused: %v", item.Name, err)
				continue
			}
			for _, each := range item.Texts {
				compared++
				var notes []jsontext.Note
				if each.kind == "json" {
					notes = jsontext.Check(each.text, schema)
				} else {
					notes = Check(each.text, schema)
				}
				for _, note := range notes {
					rules[note.Rule]++
				}
				if got, want := writtenNotes(notes), pythonNotes(t, each.notes); got != want {
					t.Errorf("the schema %s and the %s text\n%s\ngive the notes\n%s\nnot\n%s",
						item.Name, each.kind, short(each.text), short(got), short(want))
				}
			}
		}
	}
	t.Logf("%d texts checked against a schema, %d schemas refused: %v", compared, refused, rules)
	for _, rule := range []string{"schema-required", "schema-type", "schema-enum", "schema-unknown-key", "schema-not-allowed", "boolean-word"} {
		if rules[rule] == 0 {
			t.Errorf("no text broke the rule %s", rule)
		}
	}
}

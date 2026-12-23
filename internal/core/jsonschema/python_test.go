package jsonschema

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// What the Python ldo's core.json_schema gave, written by testdata/python.py into
// testdata/python.json: patterns and the texts each one matches, schemas and every
// problem each finds in each document, the schemas it refuses and why, and the two small
// things a schema's references and group names lean on. This package is held to all of
// it, but for what python.py marks as different here: a pattern Go's regexp cannot do.

type pythonFile struct {
	Texts    []string            `json:"texts"`
	Patterns []pythonPatternCase `json:"patterns"`
	Schemas  []pythonSchemaCase  `json:"schemas"`
	Unquote  [][2]string         `json:"unquote"`
	Names    []pythonName        `json:"names"`
}

// pythonPatternCase is a pattern and what Python's re made of it: "ok", "refused" or "crash".
// Needs is what it uses that Go's regexp has not got, and Matches a 1 or a 0 for each of
// the file's texts, then each of its own, then Piece taken each of Times times over; or a
// ? where Python was still searching.
type pythonPatternCase struct {
	Pattern string   `json:"pattern"`
	Python  string   `json:"python"`
	Needs   []string `json:"needs"`
	Texts   []string `json:"texts"`
	Piece   string   `json:"piece"`
	Times   []int    `json:"times"`
	Matches string   `json:"matches"`
}

// pythonSchemaCase is a schema and either why the Python refuses it or the problems it finds
// in each document. Here is the refusal this package gives where it is to differ.
type pythonSchemaCase struct {
	Schema    string            `json:"schema"`
	Name      string            `json:"name"`
	Refused   *string           `json:"refused"`
	Hint      string            `json:"hint"`
	Crash     string            `json:"crash"`
	Documents []string          `json:"documents"`
	Results   []json.RawMessage `json:"results"`
	Here      *pythonRefusal    `json:"here"`
}

type pythonRefusal struct {
	Refused string `json:"refused"`
	Hint    string `json:"hint"`
}

// pythonName is a text and whether a group may have it as its name.
type pythonName struct {
	text string
	name bool
}

func (n *pythonName) UnmarshalJSON(data []byte) error {
	var parts []json.RawMessage
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	if err := json.Unmarshal(parts[0], &n.text); err != nil {
		return err
	}
	return json.Unmarshal(parts[1], &n.name)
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

// pythonFiles is testdata/python.json and each file JSONSCHEMA_PYTHON_CASES names (with
// commas between them), for a longer comparison than the one kept here.
func pythonFiles(t *testing.T) []pythonFile {
	t.Helper()
	files := []pythonFile{readPythonFile(t, "testdata/python.json")}
	if len(files[0].Patterns) == 0 || len(files[0].Schemas) == 0 {
		t.Fatal("testdata/python.json has no cases")
	}
	if more := os.Getenv("JSONSCHEMA_PYTHON_CASES"); more != "" {
		for _, path := range strings.Split(more, ",") {
			files = append(files, readPythonFile(t, path))
		}
	}
	return files
}

func TestPatternsMatchWhatPythonMatches(t *testing.T) {
	read, refused, different, compared := 0, 0, 0, 0
	for _, file := range pythonFiles(t) {
		for _, item := range file.Patterns {
			pattern, ok := readPattern(item.Pattern)
			wanted := item.Python == "ok" && len(item.Needs) == 0
			if ok != wanted {
				t.Errorf("the pattern %q: read here is %v, where Python gave %s and it needs %v",
					item.Pattern, ok, item.Python, item.Needs)
				continue
			}
			switch {
			case !ok && item.Python == "ok":
				different++
				continue
			case !ok:
				refused++
				continue
			}
			read++
			texts := append(append([]string{}, file.Texts...), item.Texts...)
			for _, times := range item.Times {
				texts = append(texts, strings.Repeat(item.Piece, times))
			}
			if len(texts) != len(item.Matches) {
				t.Fatalf("the pattern %q has %d texts and %d answers", item.Pattern, len(texts), len(item.Matches))
			}
			for index, text := range texts {
				if item.Matches[index] == '?' {
					continue
				}
				compared++
				if found := pattern.search(text); found != (item.Matches[index] == '1') {
					t.Errorf("the pattern %q in %.40q (%d bytes): %v here, not as Python has it", item.Pattern, text, len(text), found)
				}
			}
		}
	}
	t.Logf("%d patterns read, %d refused by both, %d refused here alone, %d searches", read, refused, different, compared)
	if read < 900 || refused < 300 || different < 20 || compared < 80000 {
		t.Errorf("too little was compared: %d read, %d refused by both, %d refused here alone, %d searches",
			read, refused, different, compared)
	}
}

// written is what a schema found in a document, as python.py writes it: each problem as
// [path, key, severity, rule, message].
func written(t *testing.T, problems []Problem) string {
	t.Helper()
	found := make([][]any, len(problems))
	for index, problem := range problems {
		path := append([]any{}, problem.Path...)
		found[index] = []any{path, problem.Key, problem.Severity, problem.Rule, problem.Message}
	}
	return compact(t, found)
}

// compact is a value as JSON, with nothing escaped that need not be.
func compact(t *testing.T, value any) string {
	t.Helper()
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(buffer.String(), "\n")
}

func TestSchemasFindWhatThePythonFinds(t *testing.T) {
	refused, checked, problems := 0, 0, 0
	rules := map[string]int{}
	for _, file := range pythonFiles(t) {
		for _, item := range file.Schemas {
			schema, err := FromText(item.Schema, item.Name)
			wanted := item.Here
			if wanted == nil && item.Refused != nil {
				wanted = &pythonRefusal{Refused: *item.Refused, Hint: item.Hint}
			}
			if wanted == nil && item.Crash != "" {
				t.Fatalf("the schema %s: the Python fails (%s) and python.py says nothing of this package", item.Name, item.Crash)
			}
			if wanted != nil {
				refused++
				if err == nil {
					t.Errorf("the schema %s is read here, and should be refused: %s\n%s", item.Name, wanted.Refused, item.Schema)
				} else if err.Error() != wanted.Refused || errs.HintOf(err) != wanted.Hint {
					t.Errorf("the schema %s is refused with\n  %s (%s)\nnot\n  %s (%s)\n%s",
						item.Name, err.Error(), errs.HintOf(err), wanted.Refused, wanted.Hint, item.Schema)
				}
				continue
			}
			if err != nil {
				t.Errorf("the schema %s is refused here, and the Python reads it: %v\n%s", item.Name, err, item.Schema)
				continue
			}
			for index, text := range item.Documents {
				parsed, err := jsontext.Parse(text, false)
				if err != nil {
					t.Errorf("the document %s is not read here: %v", text, err)
					continue
				}
				var found []Problem
				for _, document := range parsed.Documents {
					found = append(found, schema.Check(document)...)
				}
				var python any
				if err := json.Unmarshal(item.Results[index], &python); err != nil {
					t.Fatal(err)
				}
				checked++
				problems += len(found)
				for _, problem := range found {
					rules[problem.Rule]++
				}
				if ours, theirs := written(t, found), compact(t, python); ours != theirs {
					t.Errorf("the schema %s with %s gives\n  %s\nnot\n  %s\n%s", item.Name, text, ours, theirs, item.Schema)
				}
			}
		}
	}
	t.Logf("%d schemas refused, %d documents checked, %d problems", refused, checked, problems)
	if refused < 100 || checked < 1000 || problems < 800 {
		t.Errorf("too little was compared: %d schemas refused, %d documents checked, %d problems", refused, checked, problems)
	}
	for _, rule := range []string{
		"schema-any-of", "schema-const", "schema-count", "schema-dependencies", "schema-deprecated", "schema-enum", "schema-length",
		"schema-not", "schema-not-allowed", "schema-one-of", "schema-pattern", "schema-range", "schema-required",
		"schema-type", "schema-unique", "schema-unknown-key",
	} {
		if rules[rule] == 0 {
			t.Errorf("no document broke the rule %s", rule)
		}
	}
}

func TestEscapesInAReferenceAreReadAsPythonReadsThem(t *testing.T) {
	for _, file := range pythonFiles(t) {
		for _, item := range file.Unquote {
			if found := unquote(item[0]); found != item[1] {
				t.Errorf("unquote(%q) is %q, not %q", item[0], found, item[1])
			}
		}
	}
}

func TestAGroupsNameIsWhatPythonTakesForOne(t *testing.T) {
	for _, file := range pythonFiles(t) {
		for _, item := range file.Names {
			if found := isIdentifier(item.text); found != item.name {
				t.Errorf("isIdentifier(%q) is %v, not %v", item.text, found, item.name)
			}
		}
	}
}

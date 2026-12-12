package yamlreader

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// What the Python ldo's core.yaml_reader gave for each text in testdata/python.json, in
// full: parse's documents (each value typed, so a whole number is not a float) and
// notes, or its error (message, hint, rule, line, column and detail); and scan's notes,
// plains, error, and Places for every path in every document and for paths just off
// them, with which maps and lists are one and the same (an alias gives the very value).
// The file was written by the Python, from texts chosen to reach every construct and
// every refusal, with texts cut short and changed.

func TestTheReaderGivesWhatThePythonGives(t *testing.T) {
	compareWithPython(t, "testdata/python.json")
}

// compareWithPython reads each text in a file the Python wrote and compares all it gave
// with what this package gives.
func compareWithPython(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]any
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatalf("%s holds no cases", path)
	}
	differing := 0
	for number, want := range cases {
		text, _ := want["text"].(string)
		if _, crashed := want["crash"]; crashed {
			t.Errorf("case %d: the Python fell over on %q, so there is nothing to compare", number, text)
			continue
		}
		got := outcome(text)
		for _, part := range []string{"parse", "scan"} {
			if reflect.DeepEqual(got[part], want[part]) {
				continue
			}
			differing++
			if differing <= 20 {
				t.Errorf("case %d: %s of %q\n got: %s\nwant: %s", number, part, text, encoded(got[part]), encoded(want[part]))
			}
		}
	}
	if differing > 0 {
		t.Errorf("%d of %d cases differ from the Python", differing, len(cases))
	}
}

func encoded(found any) string {
	text, err := json.Marshal(found)
	if err != nil {
		return err.Error()
	}
	return string(text)
}

// outcome is what Parse and Scan give for text, in the shape the Python's was written.
func outcome(text string) map[string]any {
	parsed := parseOutcome(text)
	return map[string]any{"parse": parsed, "scan": scanOutcome(text, parsed)}
}

func parseOutcome(text string) map[string]any {
	parsed, err := Parse(text)
	if err != nil {
		return map[string]any{"error": errorShape(err)}
	}
	return map[string]any{"documents": typedAll(parsed.Documents), "notes": noteShapes(parsed.Notes)}
}

func scanOutcome(text string, parsed map[string]any) map[string]any {
	found := Scan(text)
	plains := []any{}
	for _, plain := range found.Plains {
		plains = append(plains, []any{plain.Text, float64(plain.Line), float64(plain.Column), plain.Key})
	}
	out := map[string]any{
		"notes":  noteShapes(found.Notes),
		"plains": plains,
		"error":  errorShape(found.Err),
		"places": nil,
		"shared": []any{},
	}
	if found.Err != nil && reflect.DeepEqual(out["error"], parsed["error"]) {
		out["error"] = "as parse" // the error Parse gave, unless Scan gives another
	}
	documents := typedAll(found.Documents)
	wanted, _ := parsed["documents"].([]any)
	if wanted == nil {
		wanted = []any{}
	}
	if !reflect.DeepEqual(documents, wanted) {
		out["documents"] = documents // never, unless Scan and Parse read differently
	}
	if found.Places != nil {
		placed := []any{}
		sharing := &shared{maps: map[*yamltext.Pair]int{}, lists: map[*any]int{}}
		for number, document := range found.Documents {
			var every []value.Path
			paths(document, value.Path{number}, &every, sharing)
			for _, path := range every {
				line, column := found.Places.At(path[0].(int), path[1:], false)
				keyLine, keyColumn := found.Places.At(path[0].(int), path[1:], true)
				placed = append(placed, []any{
					pathShape(path), float64(line), float64(column), float64(keyLine), float64(keyColumn),
				})
			}
		}
		out["places"] = placed
		out["shared"] = sharing.found()
	}
	return out
}

// shared is which maps and lists are held at more than one path: each group in the order
// first met.
type shared struct {
	maps   map[*yamltext.Pair]int
	lists  map[*any]int
	groups [][]any
}

func (s *shared) mapping(found yamltext.Ordered, path value.Path) {
	group, known := s.maps[&found[0]]
	if !known {
		group = len(s.groups)
		s.maps[&found[0]] = group
		s.groups = append(s.groups, nil)
	}
	s.groups[group] = append(s.groups[group], pathShape(path))
}

func (s *shared) list(found []any, path value.Path) {
	group, known := s.lists[&found[0]]
	if !known {
		group = len(s.groups)
		s.lists[&found[0]] = group
		s.groups = append(s.groups, nil)
	}
	s.groups[group] = append(s.groups[group], pathShape(path))
}

func (s *shared) found() []any {
	found := []any{}
	for _, group := range s.groups {
		if len(group) > 1 {
			found = append(found, group)
		}
	}
	return found
}

// paths is every path in found, and paths just off it: a key that is not there, a number
// for a key, an item past the end, the last item counted from the end, and a key for an
// item.
func paths(found any, path value.Path, out *[]value.Path, sharing *shared) {
	*out = append(*out, path)
	switch held := found.(type) {
	case yamltext.Ordered:
		if len(held) > 0 {
			sharing.mapping(held, path)
		}
		*out = append(*out, path.With("no such key"), path.With(1))
		for _, pair := range held {
			paths(pair.Value, path.With(pair.Key), out, sharing)
		}
	case []any:
		if len(held) > 0 {
			sharing.list(held, path)
			*out = append(*out, path.With(-1))
		}
		*out = append(*out, path.With(len(held)), path.With("key"))
		for index, item := range held {
			paths(item, path.With(index), out, sharing)
		}
	}
}

func pathShape(path value.Path) []any {
	found := make([]any, len(path))
	for index, step := range path {
		if number, whole := step.(int); whole {
			found[index] = float64(number)
		} else {
			found[index] = step
		}
	}
	return found
}

func typedAll(documents []any) []any {
	found := make([]any, len(documents))
	for index, document := range documents {
		found[index] = typed(document)
	}
	return found
}

// typed is a value with its type said: a whole number is its decimal digits, and a float
// its bits, so 10 and 10.0, and 0.0 and -0.0, are told apart.
func typed(found any) any {
	switch held := found.(type) {
	case yamltext.Ordered:
		pairs := []any{}
		for _, pair := range held {
			pairs = append(pairs, []any{pair.Key, typed(pair.Value)})
		}
		return map[string]any{"map": pairs}
	case []any:
		items := []any{}
		for _, item := range held {
			items = append(items, typed(item))
		}
		return map[string]any{"list": items}
	case nil, bool, string:
		return held
	case json.Number:
		return map[string]any{"whole": held.String()}
	case float64:
		if math.IsNaN(held) {
			return map[string]any{"float": "nan"}
		}
		return map[string]any{"float": fmt.Sprintf("%016x", math.Float64bits(held))}
	}
	return fmt.Sprintf("a %T, which no document holds", found)
}

func errorShape(err error) any {
	if err == nil {
		return nil
	}
	found := map[string]any{"message": err.Error(), "hint": errs.HintOf(err), "kind": "input"}
	if !errs.Is(err, errs.Input) {
		found["kind"] = "not an Input error"
	}
	var refused *NotYAMLError
	if errors.As(err, &refused) {
		found["kind"] = "not-yaml"
		found["rule"] = refused.Rule
		found["line"] = float64(refused.Line)
		found["column"] = float64(refused.Column)
		found["detail"] = refused.Detail
	}
	return found
}

func noteShapes(notes []jsontext.Note) []any {
	found := []any{}
	for _, note := range notes {
		found = append(found, []any{float64(note.Line), float64(note.Column), note.Severity, note.Rule, note.Message})
	}
	return found
}

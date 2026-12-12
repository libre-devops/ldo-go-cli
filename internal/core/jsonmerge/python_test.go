package jsonmerge

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// testdata/python.json is what the Python ldo's core.json_merge gave for each merge,
// written by testdata/python.py: every mode, with strict and without, over documents that line up
// in part, with the result, every change, and each error in full. Its "about" says what
// it holds.
func TestAsThePythonDoes(t *testing.T) {
	for _, file := range pythonFiles() {
		for number, item := range objects(t, file, "cases") {
			t.Run(fmt.Sprintf("%s/%d", filepath.Base(file), number), func(t *testing.T) {
				asThePythonDoes(t, item)
			})
		}
	}
}

func asThePythonDoes(t *testing.T, item yamltext.Ordered) {
	held, _ := item.Get("documents")
	given := fromPython(held).([]any)
	before := sharedcases.TypedShape(given)
	python := object(item, "python")

	found, err := mergeAsTyped(item, given)
	if refused, failed := python.Get("error"); failed {
		sameError(t, err, refused.(yamltext.Ordered))
	} else if err != nil {
		t.Fatalf("got %v, and the Python merges them", err)
	} else {
		result, _ := python.Get("result")
		if got, want := sharedcases.TypedShape(found.Document), sharedcases.TypedShape(fromPython(result)); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
		sameChanges(t, found.Changes, python, "changes")
	}
	if got := sharedcases.TypedShape(given); got != before {
		t.Errorf("the documents given are now %s, were %s", got, before)
	}
}

// mergeAsTyped merges a case's documents with its patch, lists (as typed) and strict.
func mergeAsTyped(item yamltext.Ordered, given []any) (Merged, error) {
	patch, _ := item.Get("patch")
	strict, _ := item.Get("strict")
	options := Options{Patch: patch.(bool), Strict: strict.(bool)}
	if typed, _ := item.Get("lists"); typed != nil {
		parsed, err := ParseLists(typed.(string))
		if err != nil {
			return Merged{}, err
		}
		options.Lists = parsed
	}
	return Merge(given, options)
}

// sameChanges fails unless changes are the ones the Python listed under key.
func sameChanges(t *testing.T, changes []Change, python yamltext.Ordered, key string) {
	t.Helper()
	listed, _ := python.Get(key)
	items, _ := listed.([]any)
	want := make([]Change, len(items))
	for index, item := range items {
		found := item.(yamltext.Ordered)
		before, _ := found.Get("before")
		after, _ := found.Get("after")
		number, _ := found.Get("document")
		count, _ := value.Int(number)
		want[index] = Change{
			Path: sharedcases.Text(found, "path"), Kind: sharedcases.Text(found, "kind"),
			Before: fromPython(before), After: fromPython(after), Document: count,
		}
	}
	if changes == nil {
		t.Error("no changes is an empty list, not none")
	}
	if got := written(changes); got != written(want) {
		t.Errorf("the %s are %s, want %s", key, got, written(want))
	}
}

// sameError fails unless err is the error the Python raised: its kind, message and hint,
// and for a strict one the keys it lists.
func sameError(t *testing.T, err error, python yamltext.Ordered) {
	t.Helper()
	if !errs.Is(err, errs.Input) {
		t.Fatalf("got %v, want the error %q", err, sharedcases.Text(python, "message"))
	}
	if err.Error() != sharedcases.Text(python, "message") {
		t.Errorf("got %q, want %q", err.Error(), sharedcases.Text(python, "message"))
	}
	if got := errs.HintOf(err); got != sharedcases.Text(python, "hint") {
		t.Errorf("the hint is %q, want %q", got, sharedcases.Text(python, "hint"))
	}
	var strict *StrictMergeError
	if errors.As(err, &strict) != (sharedcases.Text(python, "kind") == "strict") {
		t.Fatalf("%v: want a %s error", err, sharedcases.Text(python, "kind"))
	}
	if strict != nil {
		sameChanges(t, strict.Unknown, python, "unknown")
	}
}

func TestSameAsThePythonDoes(t *testing.T) {
	for _, file := range pythonFiles() {
		same := object(readFile(t, file), "same")
		held, _ := same.Get("values")
		values := fromPython(held).([]any)
		held, _ = same.Get("python")
		rows := held.([]any)
		if len(values) == 0 || len(rows) != len(values) {
			t.Fatalf("%s has %d values and %d rows", file, len(values), len(rows))
		}
		for row, left := range values {
			for column, right := range values {
				want := rows[row].([]any)[column].(bool)
				if got := Same(left, right); got != want {
					t.Errorf("%v and %v: got %v, want %v", left, right, got, want)
				}
			}
		}
	}
}

func TestListsAsThePythonReadsThem(t *testing.T) {
	for _, file := range pythonFiles() {
		for _, item := range objects(t, file, "lists") {
			text := sharedcases.Text(item, "text")
			python := object(item, "python")
			parsed, err := ParseLists(text)
			if refused, failed := python.Get("error"); failed {
				sameError(t, err, append(refused.(yamltext.Ordered), yamltext.Pair{Key: "kind", Value: "input"}))
				continue
			}
			if err != nil {
				t.Errorf("%q: got %v, and the Python reads it", text, err)
				continue
			}
			key, keyed := parsed.Key()
			wanted, _ := python.Get("key")
			if parsed.Mode() != sharedcases.Text(python, "mode") || keyed != (wanted != nil) || (keyed && key != wanted) {
				t.Errorf("%q: got %s with %q, want %s with %v", text, parsed.Mode(), key, sharedcases.Text(python, "mode"), wanted)
			}
		}
	}
}

// pythonFiles is the file the Python wrote for these tests, and one more when
// JSONMERGE_PYTHON_CASES names it: testdata/python.py says how to write a longer one.
func pythonFiles() []string {
	files := []string{filepath.Join("testdata", "python.json")}
	if more := os.Getenv("JSONMERGE_PYTHON_CASES"); more != "" {
		files = append(files, more)
	}
	return files
}

// readFile is a file the Python wrote, read.
func readFile(t *testing.T, file string) yamltext.Ordered {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := yamltext.Decode(data, true)
	if err != nil {
		t.Fatalf("%s is not JSON: %v", file, err)
	}
	return decoded.(yamltext.Ordered)
}

// objects is the objects listed under key in a file the Python wrote.
func objects(t *testing.T, file, key string) []yamltext.Ordered {
	t.Helper()
	listed, _ := readFile(t, file).Get(key)
	items, _ := listed.([]any)
	found := make([]yamltext.Ordered, 0, len(items))
	for _, item := range items {
		found = append(found, item.(yamltext.Ordered))
	}
	if len(found) == 0 {
		t.Fatalf("%s has no %s", file, key)
	}
	return found
}

func object(from yamltext.Ordered, key string) yamltext.Ordered {
	held, _ := from.Get(key)
	found, _ := held.(yamltext.Ordered)
	return found
}

// fromPython is a value the Python wrote, in the shape every document has. JSON has no
// NaN or infinity, so the Python wrote each as {"\x00float": "nan"}.
func fromPython(held any) any {
	switch found := held.(type) {
	case yamltext.Ordered:
		if name, ok := found.Get("\x00float"); ok && len(found) == 1 {
			return map[string]float64{"nan": math.NaN(), "inf": math.Inf(1), "-inf": math.Inf(-1)}[name.(string)]
		}
		object := make(yamltext.Ordered, len(found))
		for index, pair := range found {
			object[index] = yamltext.Pair{Key: pair.Key, Value: fromPython(pair.Value)}
		}
		return object
	case []any:
		list := make([]any, len(found))
		for index, item := range found {
			list[index] = fromPython(item)
		}
		return list
	}
	return value.Normal(held)
}

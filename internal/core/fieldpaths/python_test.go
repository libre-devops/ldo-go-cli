package fieldpaths

import (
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

// testdata/python.json is what the Python ldo's core.field_paths gave for each document
// and path, written by testdata/python.py: paths of every form, well formed and not, into
// documents whose keys need brackets, quotes and escapes. Its "about" says what it holds.
func TestAsThePythonDoes(t *testing.T) {
	for _, file := range pythonFiles() {
		for number, item := range objects(t, file, "cases") {
			path := sharedcases.Text(item, "path")
			t.Run(fmt.Sprintf("%s/%d/%q", filepath.Base(file), number, path), func(t *testing.T) {
				asThePythonDoes(t, item, path)
			})
		}
	}
}

func asThePythonDoes(t *testing.T, item yamltext.Ordered, path string) {
	held, _ := item.Get("document")
	data := fromPython(held)
	before := sharedcases.TypedShape(data)
	python := object(item, "python")

	steps, err := Parse(path)
	if _, shown := python.Get("display"); !shown {
		sameError(t, err, object(python, "error"))
		return
	}
	if err != nil {
		t.Fatalf("got %v, and the Python reads it", err)
	}
	if got := Display(steps); got != sharedcases.Text(python, "display") {
		t.Errorf("written as %q, want %q", got, sharedcases.Text(python, "display"))
	}
	matches, err := Resolve(data, steps)
	if refused, found := python.Get("error"); found {
		sameError(t, err, refused.(yamltext.Ordered))
	} else if err != nil {
		t.Fatalf("got %v, and the Python finds it", err)
	} else {
		sameAsPython(t, matches, python)
	}
	if sharedcases.TypedShape(data) != before {
		t.Error("the document was changed")
	}
}

func sameAsPython(t *testing.T, matches []Match, python yamltext.Ordered) {
	found := make([]any, len(matches))
	for index, match := range matches {
		found[index] = yamltext.Ordered{{Key: "path", Value: match.Path}, {Key: "value", Value: match.Value}}
	}
	held, _ := python.Get("matches")
	if got, want := sharedcases.TypedShape(found), sharedcases.TypedShape(fromPython(held)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// sameError fails unless err is the error the Python raised: its kind, message and hint.
func sameError(t *testing.T, err error, python yamltext.Ordered) {
	t.Helper()
	kinds := map[string]errs.Kind{"input": errs.Input, "not-found": errs.NotFound}
	if !errs.Is(err, kinds[sharedcases.Text(python, "kind")]) {
		t.Fatalf("got %v, want the %s error %q", err, sharedcases.Text(python, "kind"), sharedcases.Text(python, "message"))
	}
	if err.Error() != sharedcases.Text(python, "message") {
		t.Errorf("got %q, want %q", err.Error(), sharedcases.Text(python, "message"))
	}
	if got := errs.HintOf(err); got != sharedcases.Text(python, "hint") {
		t.Errorf("the hint is %q, want %q", got, sharedcases.Text(python, "hint"))
	}
}

func TestKeyPathAsThePythonDoes(t *testing.T) {
	for _, file := range pythonFiles() {
		for _, item := range objects(t, file, "key_paths") {
			path, key := sharedcases.Text(item, "path"), sharedcases.Text(item, "key")
			if got := KeyPath(path, key); got != sharedcases.Text(item, "python") {
				t.Errorf("%q then %q is %q, want %q", path, key, got, sharedcases.Text(item, "python"))
			}
		}
	}
}

// pythonFiles is the file the Python wrote for these tests, and one more when
// FIELDPATHS_PYTHON_CASES names it: testdata/python.py says how to write a longer one.
func pythonFiles() []string {
	files := []string{filepath.Join("testdata", "python.json")}
	if more := os.Getenv("FIELDPATHS_PYTHON_CASES"); more != "" {
		files = append(files, more)
	}
	return files
}

// objects is the objects listed under key in a file the Python wrote.
func objects(t *testing.T, file, key string) []yamltext.Ordered {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := yamltext.Decode(data, true)
	if err != nil {
		t.Fatalf("%s is not JSON: %v", file, err)
	}
	listed, _ := decoded.(yamltext.Ordered).Get(key)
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

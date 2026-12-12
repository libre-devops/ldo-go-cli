package jsonpatch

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

// testdata/python.json is what the Python ldo's core.json_patch gave for each document
// and patch, written by testdata/python.py: every op, pointers good and bad, - and the escapes ~0
// and ~1, and patches that fail part of the way through. Its "about" says what it holds.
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
	found, _ := item.Get("document")
	given := fromPython(found)
	found, _ = item.Get("patch")
	patch := fromPython(found)
	before := sharedcases.TypedShape([]any{given, patch})
	python, _ := item.Get("python")

	changed, err := Apply(given, patch)
	if refused, failed := python.(yamltext.Ordered).Get("error"); failed {
		if !errs.Is(err, errs.Input) || changed != nil {
			t.Fatalf("got %v and %v, want the error %q", changed, err, sharedcases.Text(refused.(yamltext.Ordered), "message"))
		}
		if err.Error() != sharedcases.Text(refused.(yamltext.Ordered), "message") {
			t.Errorf("got %q, want %q", err.Error(), sharedcases.Text(refused.(yamltext.Ordered), "message"))
		}
		if got := errs.HintOf(err); got != sharedcases.Text(refused.(yamltext.Ordered), "hint") {
			t.Errorf("the hint is %q, want %q", got, sharedcases.Text(refused.(yamltext.Ordered), "hint"))
		}
	} else if err != nil {
		t.Fatalf("got %v, and the Python applies it", err)
	} else {
		result, _ := python.(yamltext.Ordered).Get("result")
		if got, want := sharedcases.TypedShape(changed), sharedcases.TypedShape(fromPython(result)); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if got := sharedcases.TypedShape([]any{given, patch}); got != before {
		t.Errorf("the document and the patch are now %s, were %s", got, before)
	}
}

// pythonFiles is the file the Python wrote for these tests, and one more when
// JSONPATCH_PYTHON_CASES names it: testdata/python.py says how to write a longer one.
func pythonFiles() []string {
	files := []string{filepath.Join("testdata", "python.json")}
	if more := os.Getenv("JSONPATCH_PYTHON_CASES"); more != "" {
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

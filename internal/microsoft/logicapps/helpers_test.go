package logicapps

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// decoded is JSON text as a document holds it: keys in order, numbers as written.
func decoded(t testing.TB, text string) any {
	t.Helper()
	found, err := yamltext.Decode([]byte(text), true)
	if err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	return found
}

// objectOf is JSON text of an object, as a document holds one.
func objectOf(t testing.TB, text string) yamltext.Ordered {
	t.Helper()
	found, ok := decoded(t, text).(yamltext.Ordered)
	if !ok {
		t.Fatalf("not an object: %s", text)
	}
	return found
}

// fixture is the text of a file in testdata: the Python tests' fixtures, written by the
// Python.
func fixture(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// documentOf is a workflow document read from JSON text, named handler when it names
// itself nothing.
func documentOf(t testing.TB, text string) Document {
	t.Helper()
	document, err := Parse(text, "<string>", "handler")
	if err != nil {
		t.Fatal(err)
	}
	return document
}

// bareWith is a bare definition holding the actions given as JSON text.
func bareWith(actions string) string {
	return `{"triggers": {"manual": {"type": "Request"}}, "actions": ` + actions + `}`
}

// written is a value as Python's json.dumps writes it, which tells 2 from "2" and from
// 2.0, so a test can say what it expects in one line.
func written(t testing.TB, found any) string {
	t.Helper()
	text, err := dumps(adopt(found))
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// same fails the test when a value is not what the JSON text says.
func same(t testing.TB, found any, want string) {
	t.Helper()
	if got := written(t, found); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// refused fails the test unless err is an *EvaluationError whose message holds part.
func refused(t testing.TB, err error, part string) *EvaluationError {
	t.Helper()
	fault, ok := err.(*EvaluationError)
	if !ok {
		t.Fatalf("got %T (%v), want an *EvaluationError holding %q", err, err, part)
	}
	if !strings.Contains(fault.Error(), part) {
		t.Fatalf("got %q, want it to hold %q", fault.Error(), part)
	}
	return fault
}

package copilot

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/copilotfake"
)

// dropped, given for a value to edited, takes the key or the item away.
var dropped = struct{ dropped bool }{true}

// read is a value written as YAML or JSON.
func read(t *testing.T, text string) any {
	t.Helper()
	parsed, err := yamlreader.Parse(text)
	if err != nil {
		t.Fatalf("%v in %s", err, text)
	}
	return parsed.Documents[0]
}

// edited is a document, given as JSON or YAML text, with the value at path another: given
// as YAML text, or dropped. One past a list's end is added to it.
func edited(t *testing.T, text string, held any, path ...any) string {
	t.Helper()
	if written, isText := held.(string); isText {
		held = read(t, written)
	}
	return jsontext.Dumps(put(t, read(t, text), held, path), 2)
}

func put(t *testing.T, document, held any, path []any) any {
	t.Helper()
	if len(path) == 0 {
		return held
	}
	switch step := path[0].(type) {
	case string:
		object := slices.Clone(document.(value.Object))
		if held == any(dropped) && len(path) == 1 {
			return object.Delete(step)
		}
		return object.Set(step, put(t, at(object, step), held, path[1:]))
	case int:
		list := slices.Clone(document.([]any))
		if held == any(dropped) && len(path) == 1 {
			return slices.Delete(list, step, step+1)
		}
		if step == len(list) {
			list = append(list, yamltext.Ordered{})
		}
		list[step] = put(t, list[step], held, path[1:])
		return list
	}
	t.Fatalf("%v is no step of a path", path[0])
	return nil
}

// place is a finding without its file and its message.
type place struct{ level, rule, path string }

// placesOf is where each finding of the levels given is: any level, when none is.
func placesOf(findings []Finding, levels ...string) []place {
	found := []place{}
	for _, one := range findings {
		if len(levels) == 0 || slices.Contains(levels, one.Level) {
			found = append(found, place{one.Level, one.Rule, one.Path})
		}
	}
	return found
}

func validated(t *testing.T, store bool, paths ...string) []Finding {
	t.Helper()
	found, err := Validate(paths, store)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func sayPlaces(t *testing.T, name string, got, want []place) {
	t.Helper()
	if !(len(got) == 0 && len(want) == 0) && !reflect.DeepEqual(got, want) {
		t.Errorf("%s: found %v, want %v", name, got, want)
	}
}

// folderOf writes files to a new folder of the name given, and is its path.
func folderOf(t *testing.T, name string, files copilotfake.Files) string {
	t.Helper()
	return files.Folder(t, filepath.Join(t.TempDir(), name))
}

func zipOf(t *testing.T, name string, files copilotfake.Files) string {
	t.Helper()
	return files.Zip(t, filepath.Join(t.TempDir(), name))
}

// lowered sets a limit for a test.
func lowered[N int | int64](t *testing.T, limit *N, to N) {
	t.Helper()
	before := *limit
	*limit = to
	t.Cleanup(func() { *limit = before })
}

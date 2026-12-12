package jsonmerge

import (
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// sharedErrors is what each error a shared case names is, here; Merge-LdoJson has its own
// table, as the Python has.
var sharedErrors = map[string]string{
	"nothing-to-merge": "there is nothing to merge",
	"lists-with-patch": "a merge patch always replaces lists",
	"bad-lists":        "cannot merge lists by",
}

// runShared merges a shared case's documents as the case says.
func runShared(item yamltext.Ordered) (Merged, error) {
	options := Options{Patch: sharedcases.Text(item, "mode") == "patch"}
	if item.Has("lists") {
		parsed, err := ParseLists(sharedcases.Text(item, "lists"))
		if err != nil {
			return Merged{}, err
		}
		options.Lists = parsed
	}
	strict, _ := item.Get("strict")
	options.Strict, _ = strict.(bool)
	held, _ := item.Get("documents")
	given, _ := value.Normal(held).([]any)
	return Merge(given, options)
}

// The shared cases are the contract the Python ldo and LibreDevOpsHelpers meet too: each
// is checked as the Python's test_each_shared_case checks it.
func TestEachSharedCase(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "merge") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			found, err := runShared(item)
			refused := sharedcases.Text(item, "error")
			switch {
			case refused == "strict":
				sharedCaseIsStrict(t, item, err)
			case item.Has("error"):
				if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), sharedErrors[refused]) {
					t.Fatalf("got %v, want the input error %q", err, sharedErrors[refused])
				}
			default:
				sharedCaseMerges(t, item, found, err)
			}
		})
	}
}

func sharedCaseIsStrict(t *testing.T, item yamltext.Ordered, err error) {
	strict := strictError(t, err)
	paths := make([]any, len(strict.Unknown))
	for index, change := range strict.Unknown {
		paths[index] = change.Path
	}
	want, _ := item.Get("unknown")
	if sharedcases.Shape(paths) != sharedcases.Shape(want) {
		t.Errorf("got %v, want %v", paths, want)
	}
}

func sharedCaseMerges(t *testing.T, item yamltext.Ordered, found Merged, err error) {
	if err != nil {
		t.Fatal(err)
	}
	want, _ := item.Get("result")
	if sharedcases.Shape(found.Document) != sharedcases.Shape(want) {
		t.Errorf("got %s, want %s", sharedcases.Shape(found.Document), sharedcases.Shape(want))
	}
	if !item.Has("changes") {
		return
	}
	changes := make([]any, len(found.Changes))
	for index, change := range found.Changes {
		changes[index] = yamltext.Ordered{
			{Key: "path", Value: change.Path}, {Key: "change", Value: change.Kind},
			{Key: "from", Value: change.Before}, {Key: "to", Value: change.After},
			{Key: "document", Value: change.Document},
		}
	}
	want, _ = item.Get("changes")
	if sharedcases.Shape(changes) != sharedcases.Shape(want) {
		t.Errorf("the changes are %s, want %s", sharedcases.Shape(changes), sharedcases.Shape(want))
	}
}

func TestTheSharedCasesAreWellFormed(t *testing.T) {
	names := map[string]bool{}
	rfc := 0
	for _, item := range sharedcases.Cases(t, "merge") {
		name := sharedcases.Name(item)
		if names[name] {
			t.Errorf("%s is there twice", name)
		}
		names[name] = true
		if mode := sharedcases.Text(item, "mode"); mode != "deep" && mode != "patch" {
			t.Errorf("%s: mode %s", name, mode)
		}
		if item.Has("result") == item.Has("error") {
			t.Errorf("%s has a result and an error, or neither", name)
		}
		refused := sharedcases.Text(item, "error")
		if _, known := sharedErrors[refused]; item.Has("error") && refused != "strict" && !known {
			t.Errorf("%s: error %s", name, refused)
		}
		if item.Has("unknown") != (refused == "strict") {
			t.Errorf("%s: unknown is for a strict error", name)
		}
		if strings.HasPrefix(name, "rfc7396-") {
			rfc++
		}
	}
	if rfc != 15 {
		t.Errorf("%d of RFC 7396's 15 examples", rfc)
	}
}

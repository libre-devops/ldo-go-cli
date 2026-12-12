package fieldpaths

import (
	"encoding/json"
	"regexp"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

var atCharacter = regexp.MustCompile(`at character (\d+)`)

// The shared cases are the contract the Python ldo and LibreDevOpsHelpers meet too: each
// is checked as the Python's test_paths checks it.
func TestSharedCases(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "paths") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			held, _ := item.Get("document")
			data := value.Normal(held)
			path := sharedcases.Text(item, "path")
			problem, refused := item.Get("error")
			switch {
			case !refused || problem == nil:
				sharedCaseFinds(t, item, data, path)
			case sharedcases.Text(problem.(yamltext.Ordered), "kind") == "syntax":
				sharedCaseCannotBeRead(t, problem.(yamltext.Ordered), path)
			default:
				sharedCaseFindsNothing(t, problem.(yamltext.Ordered), data, path)
			}
		})
	}
}

func sharedCaseFinds(t *testing.T, item yamltext.Ordered, data any, path string) {
	steps, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	matches, err := Resolve(data, steps)
	if err != nil {
		t.Fatal(err)
	}
	found := make([]any, len(matches))
	for index, match := range matches {
		found[index] = yamltext.Ordered{{Key: "path", Value: match.Path}, {Key: "value", Value: match.Value}}
	}
	want, _ := item.Get("matches")
	if sharedcases.Shape(found) != sharedcases.Shape(want) {
		t.Errorf("got %s, want %s", sharedcases.Shape(found), sharedcases.Shape(want))
	}
	if got := Display(steps); got != sharedcases.Text(item, "display") {
		t.Errorf("written as %s, want %s", got, sharedcases.Text(item, "display"))
	}
}

func sharedCaseCannotBeRead(t *testing.T, problem yamltext.Ordered, path string) {
	_, err := Parse(path)
	if !errs.Is(err, errs.Input) {
		t.Fatalf("got %v, want an input error", err)
	}
	// The character the message names, and null where it names none.
	var got any
	if at := atCharacter.FindStringSubmatch(err.Error()); at != nil {
		got = json.Number(at[1])
	}
	want, _ := problem.Get("character")
	if sharedcases.Shape(got) != sharedcases.Shape(want) {
		t.Errorf("%v: at character %v, want %v", err, got, want)
	}
}

func sharedCaseFindsNothing(t *testing.T, problem yamltext.Ordered, data any, path string) {
	steps, err := Parse(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Resolve(data, steps)
	if !errs.Is(err, errs.NotFound) {
		t.Fatalf("got %v, want a not found error", err)
	}
	if err.Error() != sharedcases.Text(problem, "message") {
		t.Errorf("got %q, want %q", err.Error(), sharedcases.Text(problem, "message"))
	}
	if got := errs.HintOf(err); got != sharedcases.Text(problem, "hint") {
		t.Errorf("the hint is %q, want %q", got, sharedcases.Text(problem, "hint"))
	}
}

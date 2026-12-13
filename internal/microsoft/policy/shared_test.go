package policy

import (
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The cases the Python ldo, LibreDevOpsHelpers and ldo-go share (policy-eval.json): each
// gives a definition, a resource and the outcome Azure would give.
func TestSharedCases(t *testing.T) {
	catalogue := sharedCatalogue(t)
	for _, item := range sharedcases.Cases(t, "policy-eval") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			written, _ := item.Get("definition")
			found, err := DefinitionFrom(written, "", "case", nil)
			if err != nil {
				t.Fatal(err)
			}
			given, _ := item.Get("parameters")
			parameters, _ := value.Normal(given).(object)
			values, err := ResolveParameters(found, parameters)
			if err != nil {
				t.Fatal(err)
			}
			resourceData, _ := item.Get("resource")
			resource, err := ResourceFrom(resourceData, "")
			if err != nil {
				t.Fatal(err)
			}
			related := []*Resource{}
			listed, _ := item.Get("related")
			for _, raw := range listOf(value.Normal(listed)) {
				other, err := ResourceFrom(raw, "")
				if err != nil {
					t.Fatal(err)
				}
				related = append(related, other)
			}
			now := testNow
			if text := sharedcases.Text(item, "now"); text != "" {
				if now, err = time.Parse(time.RFC3339Nano, text); err != nil {
					t.Fatal(err)
				}
			}
			result, err := Evaluate(found, resource, Settings{Parameters: values, Catalogue: catalogue, Now: now, Related: related})
			if err != nil {
				t.Fatal(err)
			}
			if expect := sharedcases.Text(item, "expect"); result.Outcome != expect {
				t.Fatalf("outcome %s, want %s: %s", result.Outcome, expect, result.Reason)
			}
			if after, ok := item.Get("resource_after"); ok && sharedcases.Shape(result.ResourceAfter) != sharedcases.Shape(after) {
				t.Errorf("the resource after is\n%s\nnot\n%s", compactJSON(result.ResourceAfter), compactJSON(value.Normal(after)))
			}
		})
	}
}

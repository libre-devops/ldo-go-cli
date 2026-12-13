package policy

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The fakes the Python ldo's tests/fakes/policy.py gives: the catalogue the shared cases
// read, a storage account, and rules and definitions on it.

var testNow = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

const (
	testSubscription = "33333333-3333-3333-3333-333333333333"
	testGroup        = "/subscriptions/" + testSubscription + "/resourceGroups/rg-app"
	storageType      = "Microsoft.Storage/storageAccounts"
	nsgType          = "Microsoft.Network/networkSecurityGroups"
	diagnosticsType  = "Microsoft.Insights/diagnosticSettings"
	tlsAlias         = storageType + "/minimumTlsVersion"
	publicBlobs      = storageType + "/allowBlobPublicAccess"
	ipValues         = storageType + "/networkAcls.ipRules[*].value"
	nsgRules         = nsgType + "/securityRules[*]"
)

// doc is JSON text as a document.
func doc(t *testing.T, text string) any {
	t.Helper()
	found, err := jsontext.Loads(text)
	if err != nil {
		t.Fatalf("not JSON: %v\n%s", err, text)
	}
	return value.Normal(found)
}

// obj is JSON text of an object, as one.
func obj(t *testing.T, text string) object {
	t.Helper()
	found, ok := doc(t, text).(object)
	if !ok {
		t.Fatalf("not an object: %s", text)
	}
	return found
}

// sharedCatalogue is the catalogue the shared cases read.
func sharedCatalogue(t *testing.T) *Catalogue {
	t.Helper()
	written, _ := sharedcases.File(t, "policy-eval").Get("aliases")
	catalogue, err := CatalogueFromJSON(written, "aliases.json")
	if err != nil {
		t.Fatal(err)
	}
	return catalogue
}

// storage is a storage account with properties (a JSON object's text).
func storage(t *testing.T, properties string) object {
	t.Helper()
	return obj(t, `{"type": "`+storageType+`", "name": "stapp", "id": "`+testGroup+`/providers/`+storageType+
		`/stapp", "location": "uksouth", "properties": `+properties+`}`)
}

// rule is a rule on storage accounts: the type, then condition, with then's effect and
// more of then (a JSON object's text, without its braces).
func rule(condition, effect, then string) string {
	if then != "" {
		then = ", " + then
	}
	return `{"if": {"allOf": [{"field": "type", "equals": "` + storageType + `"}, ` + condition + `]}, ` +
		`"then": {"effect": "` + effect + `"` + then + `}}`
}

// definition is a definition of policyRule (JSON text) in mode, with parameters (JSON
// text, or empty).
func definition(t *testing.T, policyRule, mode, parameters string) *Definition {
	t.Helper()
	text := `{"mode": "` + mode + `", "policyRule": ` + policyRule
	if parameters != "" {
		text += `, "parameters": ` + parameters
	}
	found, err := DefinitionFrom(doc(t, text+"}"), "", "test-definition", nil)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// options are what evaluating reads besides the definition and the resource.
type options struct {
	given   string
	related []string
	request string
	explain bool
}

// outcome is what found decides about resource, with the shared catalogue at testNow.
func outcome(t *testing.T, found *Definition, resource any, with options) (*Result, error) {
	t.Helper()
	given := object{}
	if with.given != "" {
		given = obj(t, with.given)
	}
	values, err := ResolveParameters(found, given)
	if err != nil {
		return nil, err
	}
	resourceFound, err := ResourceFrom(resource, "")
	if err != nil {
		return nil, err
	}
	related := []*Resource{}
	for _, text := range with.related {
		item, err := ResourceFrom(doc(t, text), "")
		if err != nil {
			t.Fatal(err)
		}
		related = append(related, item)
	}
	var request object
	if with.request != "" {
		request = obj(t, with.request)
	}
	return Evaluate(found, resourceFound, Settings{Parameters: values, Catalogue: sharedCatalogue(t), Now: testNow,
		Related: related, Request: request, Explain: with.explain})
}

// mustOutcome is outcome, failing the test on an error.
func mustOutcome(t *testing.T, found *Definition, resource any, with options) *Result {
	t.Helper()
	result, err := outcome(t, found, resource, with)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// inputError marks the test failed unless err is an Input error (and not a Failure) whose message
// holds wanted.
func inputError(t *testing.T, err error, wanted string) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("no error, want one with %q", wanted)
	case !errs.Is(err, errs.Input):
		t.Errorf("%v is not an Input error", err)
	case !strings.Contains(err.Error(), wanted):
		t.Errorf("%q does not hold %q", err.Error(), wanted)
	}
}

// failed marks the test failed unless err is a Failure whose message holds wanted.
func failed(t *testing.T, err error, wanted string) {
	t.Helper()
	var found *Failure
	switch {
	case !errors.As(err, &found):
		t.Errorf("%v is not a Failure (want %q)", err, wanted)
	case !strings.Contains(err.Error(), wanted):
		t.Errorf("%q does not hold %q", err.Error(), wanted)
	}
}

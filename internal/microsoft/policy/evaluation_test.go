package policy

import (
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

func TestAResultAsJSONWithItsTrace(t *testing.T) {
	found := definition(t, rule(`{"field": "`+publicBlobs+`", "equals": true}`, "deny", ""), "All", "")
	result := mustOutcome(t, found, storage(t, `{"allowBlobPublicAccess": true}`), options{explain: true})
	data := result.JSON()
	if get(data, "outcome") != "Deny" || get(data, "acts") != true ||
		get(data, "resource") != testGroup+"/providers/"+storageType+"/stapp" || data.Has("resource_after") {
		t.Errorf("%s", compactJSON(data))
	}
	paths := []string{}
	for _, step := range listOf(get(data, "trace")) {
		paths = append(paths, get(step, "path").(string))
	}
	if strings.Join(paths, ",") != "if.allOf[0],if.allOf[1]" {
		t.Errorf("paths: %v", paths)
	}
}

func TestNoTraceUnlessExplained(t *testing.T) {
	found := definition(t, rule(`{"field": "`+publicBlobs+`", "equals": true}`, "deny", ""), "All", "")
	if result := mustOutcome(t, found, storage(t, "{}"), options{}); len(result.Trace) != 0 || result.JSON().Has("trace") {
		t.Errorf("%v", result.Trace)
	}
}

func TestAnEffectThatIsNotOneIsRefused(t *testing.T) {
	_, err := outcome(t, definition(t, rule(`{"field": "name", "exists": true}`, "Mutate", ""), "All", ""), storage(t, "{}"), options{})
	inputError(t, err, "'Mutate' is not an effect")
}

func TestARuleWithoutItsPartsIsRefused(t *testing.T) {
	found := definition(t, `{"if": {"field": "name", "exists": true}, "then": {"effect": "audit"}}`, "All", "")
	condition := get(found.Rule, "if")
	for then, message := range map[string]string{`{}`: "then has no effect", `"audit"`: "then is an object"} {
		found.Rule = object{{Key: "if", Value: condition}, {Key: "then", Value: doc(t, then)}}
		_, err := outcome(t, found, storage(t, "{}"), options{})
		inputError(t, err, message)
	}
	found.Rule = obj(t, `{"then": {"effect": "audit"}}`)
	_, err := outcome(t, found, storage(t, "{}"), options{})
	inputError(t, err, "the policy rule has no")
}

func TestIndexedModeNeedsTheTypesCapabilities(t *testing.T) {
	found := definition(t, `{"if": {"field": "name", "exists": true}, "then": {"effect": "audit"}}`, "Indexed", "")
	_, err := outcome(t, found, obj(t, `{"type": "Microsoft.Web/sites", "name": "app"}`), options{})
	inputError(t, err, "do not say whether Microsoft.Web/sites has them")
	if !strings.Contains(errs.HintOf(err), "azure policy aliases Microsoft.Web --save aliases.json") {
		t.Errorf("hint: %s", errs.HintOf(err))
	}
}

func TestIndexedModeEvaluatesATypeWithTagsAndALocation(t *testing.T) {
	found := definition(t, `{"if": {"field": "tags['env']", "exists": false}, "then": {"effect": "audit"}}`, "Indexed", "")
	if result := mustOutcome(t, found, storage(t, "{}"), options{}); result.Outcome != "Audit" {
		t.Errorf("%s: %s", result.Outcome, result.Reason)
	}
}

func TestModifyRefusesAnAliasItCannotChange(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "modify",
		`"details": {"operations": [{"operation": "addOrReplace", "field": "`+publicBlobs+`", "value": false}]}`), "All", "")
	_, err := outcome(t, found, storage(t, "{}"), options{})
	inputError(t, err, "is not modifiable")
}

func TestModifyOperationsAzureRefuses(t *testing.T) {
	for details, message := range map[string]string{
		``:                      "Modify needs details",
		`{"operations": []}`:    "Modify needs operations",
		`{"operations": ["x"]}`: "an operation is an object",
		`{"operations": [{"operation": "replace", "field": "tags['a']", "value": 1}]}`:                                      "is not a Modify operation",
		`{"operations": [{"operation": "remove", "field": "` + tlsAlias + `"}]}`:                                            "removes tags only",
		`{"operations": [{"operation": "add", "field": "tags", "value": {}, "condition": "[equals(field('name'), 'x')]"}]}`: "cannot call field",
		`{"operations": [{"operation": "add", "field": 1, "value": 1}]}`:                                                    "field names a field, not a number",
		`{"operations": [{"operation": "add", "field": "` + storageType + `/networkAcls.ipRules[*]", "value": 1}]}`:         "not an array's members",
		`{"operations": [{"operation": "add", "field": "` + storageType + `/nonsense", "value": 1}]}`:                       "is not an alias of",
	} {
		then := ""
		if details != "" {
			then = `"details": ` + details
		}
		found := definition(t, rule(`{"field": "name", "exists": true}`, "modify", then), "All", "")
		_, err := outcome(t, found, storage(t, "{}"), options{})
		inputError(t, err, message)
	}
}

func TestModifySkipsAnOperationWhoseConditionIsFalseAndSetsEveryMember(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "modify", `"details": {"operations": [
		{"operation": "addOrReplace", "field": "tags", "value": {"a": "1"}, "condition": "[equals(1, 2)]"},
		{"operation": "add", "field": "`+storageType+`/networkAcls.defaultAction", "value": "Deny"},
		{"operation": "add", "field": "tags['keep']", "value": "new"},
		{"operation": "addOrReplace", "field": "`+storageType+`/networkAcls.ipRules[*].action", "value": "Allow"},
		{"operation": "remove", "field": "tags['Gone']"}]}`), "All", "")
	resource := storage(t, `{"networkAcls": {"ipRules": [{"value": "a"}, {"value": "b"}, "odd"]}}`).
		Set("tags", obj(t, `{"keep": "old", "gone": "x"}`))
	result := mustOutcome(t, found, resource, options{})
	if result.Outcome != "Modify" || compactJSON(get(result.ResourceAfter, "tags")) != `{"keep":"old"}` {
		t.Fatalf("%s: %s %s", result.Outcome, result.Reason, compactJSON(result.ResourceAfter))
	}
	acls := get(get(result.ResourceAfter, "properties"), "networkAcls")
	if get(acls, "defaultAction") != "Deny" ||
		compactJSON(get(acls, "ipRules")) != `[{"value":"a","action":"Allow"},{"value":"b","action":"Allow"},"odd"]` {
		t.Errorf("%s", compactJSON(acls))
	}
	if compactJSON(get(resource, "tags")) != `{"keep":"old","gone":"x"}` {
		t.Error("the resource itself is left as it was")
	}
}

func TestAModifyConditionThatIsNotTrueOrFalseFails(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "modify",
		`"details": {"operations": [{"operation": "add", "field": "tags['a']", "value": "1", "condition": "yes"}]}`), "All", "")
	if result := mustOutcome(t, found, storage(t, "{}"), options{}); result.Outcome != Failed || !result.Acts() {
		t.Errorf("%s: %s", result.Outcome, result.Reason)
	}
}

func TestAppendEntriesThatCannotBeApplied(t *testing.T) {
	for details, message := range map[string]string{
		`["x"]`: "each entry is an object",
		`[{"field": "` + storageType + `/networkAcls.ipRules[*].value", "value": "a"}]`: "([*] last)",
		`[{"field": "name.sub", "value": "a"}]`:                                         "is not a field a policy rule can name",
	} {
		found := definition(t, rule(`{"field": "name", "exists": true}`, "append", `"details": `+details), "All", "")
		_, err := outcome(t, found, storage(t, "{}"), options{})
		inputError(t, err, message)
	}
}

func TestAppendIntoAValueThatIsNotAnObjectIsRefused(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "append", `"details": {"field": "tags['a']", "value": "1"}`), "All", "")
	_, err := outcome(t, found, storage(t, "{}").Set("tags", "not an object"), options{})
	inputError(t, err, "does not lead to a property")
	star := definition(t, rule(`{"field": "name", "exists": true}`, "append",
		`"details": [{"field": "`+storageType+`/networkAcls.ipRules[*]", "value": [{"value": "x"}]}]`), "All", "")
	_, err = outcome(t, star, storage(t, `{"networkAcls": "closed"}`), options{})
	inputError(t, err, "does not lead to an array")
}

func TestAppendOfTheValueAlreadyThereChangesNothing(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "append", `"details": [{"field": "tags", "value": {"a": "1"}}]`), "All", "")
	result := mustOutcome(t, found, storage(t, "{}").Set("tags", obj(t, `{"A": "1"}`)), options{})
	if result.Outcome != "Append" || compactJSON(get(result.ResourceAfter, "tags")) != `{"A":"1"}` {
		t.Errorf("%s %s", result.Outcome, compactJSON(result.ResourceAfter))
	}
}

func TestAnAppendThatWouldChangeAValueIsDenied(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "append",
		`"details": [{"field": "`+tlsAlias+`", "value": "TLS1_2"}]`), "All", "")
	result := mustOutcome(t, found, storage(t, `{"minimumTlsVersion": "TLS1_0"}`), options{})
	if result.Outcome != "Deny" || !strings.Contains(result.Reason, "is 'TLS1_0' and the rule appends 'TLS1_2'") {
		t.Errorf("%s: %s", result.Outcome, result.Reason)
	}
}

func TestAppendTakesItsValueFromAnExpression(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "append",
		`"details": [{"field": "`+storageType+`/networkAcls.ipRules[*]", "value": [{"value": "[parameters('ip')]"}]}]`),
		"All", `{"ip": {"type": "String", "defaultValue": "10.0.0.1"}}`)
	result := mustOutcome(t, found, storage(t, "{}"), options{})
	if found := compactJSON(get(get(get(result.ResourceAfter, "properties"), "networkAcls"), "ipRules")); found != `[{"value":"10.0.0.1"}]` {
		t.Errorf("%s", found)
	}
}

func deployRule(t *testing.T, details string) *Definition {
	t.Helper()
	return definition(t, rule(`{"field": "name", "exists": true}`, "deployIfNotExists", `"details": `+details), "All", "")
}

// child is a blob service of owner, in group.
func child(name, owner, group string) string {
	id := strings.Replace(testGroup, "rg-app", group, 1) + "/providers/" + storageType + "/" + owner + "/blobServices/" + name
	return `{"type": "` + storageType + `/blobServices", "name": "` + name + `", "id": "` + id + `"}`
}

func TestDeployIfNotExistsLooksUnderTheResourceForAChildType(t *testing.T) {
	found := deployRule(t, `{"type": "`+storageType+`/blobServices", "name": "default"}`)
	for related, want := range map[string]string{
		child("default", "stapp", "rg-app"): Compliant,
		child("default", "other", "rg-app"): "DeployIfNotExists",
		child("other", "stapp", "rg-app"):   "DeployIfNotExists",
	} {
		if result := mustOutcome(t, found, storage(t, "{}"), options{related: []string{related}}); result.Outcome != want {
			t.Errorf("%s: %s, want %s", related, result.Outcome, want)
		}
	}
}

func TestIfNotExistsLooksInTheResourceGroupOrSubscription(t *testing.T) {
	vault := `{"type": "Microsoft.KeyVault/vaults", "name": "kv", "id": "` + testGroup + `/providers/Microsoft.KeyVault/vaults/kv"}`
	elsewhere := strings.Replace(vault, "rg-app", "rg-other", 1)
	otherSubscription := strings.Replace(vault, testSubscription, "44444444-4444-4444-4444-444444444444", 1)
	for _, item := range []struct{ details, related, want string }{
		{`{"type": "Microsoft.KeyVault/vaults"}`, vault, Compliant},
		{`{"type": "Microsoft.KeyVault/vaults"}`, elsewhere, "DeployIfNotExists"},
		{`{"type": "Microsoft.KeyVault/vaults", "resourceGroupName": "rg-other"}`, elsewhere, Compliant},
		{`{"type": "Microsoft.KeyVault/vaults", "existenceScope": "Subscription"}`, elsewhere, Compliant},
		{`{"type": "Microsoft.KeyVault/vaults", "existenceScope": "Subscription"}`, otherSubscription, "DeployIfNotExists"},
	} {
		if result := mustOutcome(t, deployRule(t, item.details), storage(t, "{}"), options{related: []string{item.related}}); result.Outcome != item.want {
			t.Errorf("%s with %s: %s, want %s", item.details, item.related, result.Outcome, item.want)
		}
	}
}

func TestIfNotExistsDetailsAzureRefuses(t *testing.T) {
	for details, message := range map[string]string{``: "DeployIfNotExists needs details", `"x"`: "details is an object", `{}`: "needs details.type"} {
		then := ""
		if details != "" {
			then = `"details": ` + details
		}
		found := definition(t, rule(`{"field": "name", "exists": true}`, "deployIfNotExists", then), "All", "")
		_, err := outcome(t, found, storage(t, "{}"), options{})
		inputError(t, err, message)
	}
}

func TestAnExistenceConditionReadsTheRelatedResourceAndFieldTheResource(t *testing.T) {
	found := definition(t, rule(`{"field": "name", "exists": true}`, "auditIfNotExists", `"details": {"type": "`+diagnosticsType+
		`", "existenceCondition": {"allOf": [{"field": "name", "equals": "to-law"}, {"value": "[field('name')]", "equals": "stapp"}]}}`), "All", "")
	setting := `{"type": "` + diagnosticsType + `", "name": "to-law", "properties": {}}`
	result := mustOutcome(t, found, storage(t, "{}"), options{related: []string{setting}, explain: true})
	if result.Outcome != Compliant || result.Related != "to-law" || get(result.JSON(), "related") != "to-law" {
		t.Fatalf("%s %s: %s", result.Outcome, result.Related, result.Reason)
	}
	last := result.Trace[len(result.Trace)-2:]
	if last[0].ShownPath() != "then.details.existenceCondition.allOf[0]" || last[1].ShownPath() != "then.details.existenceCondition.allOf[1]" {
		t.Errorf("%s %s", last[0].ShownPath(), last[1].ShownPath())
	}
}

func TestADefinitionWithAnNSGRuleCountsItsMembers(t *testing.T) {
	found := definition(t, `{"if": {"allOf": [{"field": "type", "equals": "`+nsgType+`"}, {"count": {"field": "`+nsgRules+
		`"}, "greater": 0}]}, "then": {"effect": "audit"}}`, "All", "")
	if result := mustOutcome(t, found, obj(t, `{"type": "`+nsgType+`", "name": "nsg", "properties": {"securityRules": [{}]}}`), options{}); result.Outcome != "Audit" {
		t.Errorf("%s: %s", result.Outcome, result.Reason)
	}
}

func TestTheRequestAndTheEffectFromAParameter(t *testing.T) {
	found := definition(t, rule(`{"value": "[requestContext().apiVersion]", "equals": "2023-01-01"}`, "[parameters('effect')]", ""),
		"All", `{"effect": `+effectParam+`}`)
	result := mustOutcome(t, found, storage(t, "{}"), options{given: `{"effect": "Deny"}`, request: `{"apiVersion": "2023-01-01"}`})
	if result.Outcome != "Deny" || result.Effect != "Deny" {
		t.Errorf("%s %s: %s", result.Outcome, result.Effect, result.Reason)
	}
	if result := mustOutcome(t, found, storage(t, "{}"), options{request: `{"apiVersion": "2024-01-01"}`}); result.Outcome != Compliant || result.Acts() {
		t.Errorf("%s: %s", result.Outcome, result.Reason)
	}
	// With no request, requestContext() is empty, and reading a property it lacks fails.
	if result := mustOutcome(t, found, storage(t, "{}"), options{}); result.Outcome != Failed {
		t.Errorf("%s: %s", result.Outcome, result.Reason)
	}
}

func TestStepsAsJSON(t *testing.T) {
	steps := StepsJSON([]Step{{Path: []any{"if", "allOf", 0}, Condition: "c", Value: "v", Result: true, Where: "w", Members: []int{1}}})
	if compactJSON(steps) != `[{"path":"if.allOf[0] (member 2)","condition":"c","value":"v","result":true,"where":"w"}]` {
		t.Errorf("%s", compactJSON(steps))
	}
}

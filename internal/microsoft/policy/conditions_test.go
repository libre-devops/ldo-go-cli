package policy

import (
	"fmt"
	"strings"
	"testing"
)

// checkWith is whether condition (JSON text) holds for resource, with request and trace.
func checkWith(t *testing.T, condition string, resource object, request string, trace *[]Step) (bool, error) {
	t.Helper()
	if resource == nil {
		resource = storage(t, "{}")
	}
	found, err := ResourceFrom(resource, "")
	if err != nil {
		t.Fatal(err)
	}
	context := &Context{Resource: found, Catalogue: sharedCatalogue(t), Parameters: object{}, Now: testNow,
		Request: object{}, Policy: obj(t, `{"definitionId": "d"}`)}
	if request != "" {
		context.Request = obj(t, request)
	}
	locate := func(path ...any) string { return fmt.Sprintf("file.json:%d:1", len(path)) }
	return NewConditions(context, trace, nil, locate).Test(doc(t, condition), []any{"if"}, false)
}

func holds(t *testing.T, condition string, resource object) bool {
	t.Helper()
	result, err := checkWith(t, condition, resource, "", nil)
	if err != nil {
		t.Fatalf("%s: %v", condition, err)
	}
	return result
}

// nsg is a network security group with a rule of each access.
func nsg(t *testing.T, access ...string) object {
	t.Helper()
	rules := []string{}
	for _, item := range access {
		rules = append(rules, `{"properties": {"access": "`+item+`"}}`)
	}
	return obj(t, `{"type": "`+nsgType+`", "name": "nsg", "properties": {"securityRules": [`+strings.Join(rules, ", ")+`]}}`)
}

func TestSameComparesAsEqualsDoes(t *testing.T) {
	for _, item := range []struct {
		left, right string
		want        bool
	}{
		{"null", "null", true},
		{"null", `""`, false},
		{`"A"`, `"a"`, true},
		{"1", `"1"`, true},
		{"[1]", `"1"`, false},
		{"true", "1", false},
		{"1", "1.0", true},
		{`[1, "A"]`, `[1, "a"]`, true},
		{`[1]`, `[1, 2]`, false},
		{`{"Key": "A"}`, `{"key": "a"}`, true},
		{`{"a": 1}`, `{"b": 1}`, false},
		{`{"a": 1}`, `{"a": 1, "b": 2}`, false},
		{"[1]", `{"a": 1}`, false},
	} {
		if Same(doc(t, item.left), doc(t, item.right)) != item.want {
			t.Errorf("Same(%s, %s) is not %v", item.left, item.right, item.want)
		}
	}
}

func TestMatchPatterns(t *testing.T) {
	if found := MatchPattern("a#?."); found != "a[0-9][A-Za-z]." {
		t.Errorf("%s", found)
	}
}

func TestOperators(t *testing.T) {
	for condition, want := range map[string]bool{
		`{"field": "name", "notLike": "x*"}`:                                                            true,
		`{"field": "tags", "like": "*"}`:                                                                false,
		`{"field": "name", "notMatch": "st###"}`:                                                        true,
		`{"field": "name", "matchInsensitively": "ST???"}`:                                              true,
		`{"field": "tags", "match": "a"}`:                                                               false,
		`{"field": "name", "notContains": "zz"}`:                                                        true,
		`{"field": "tags", "contains": "a"}`:                                                            false,
		`{"value": ["a", "B"], "contains": "b"}`:                                                        true,
		`{"value": {"Key": 1}, "containsKey": "key"}`:                                                   true,
		`{"field": "name", "notIn": ["x"]}`:                                                             true,
		`{"field": "name", "in": ["STAPP"]}`:                                                            true,
		`{"field": "tags", "notContainsKey": "a"}`:                                                      true,
		`{"field": "` + tlsAlias + `", "greater": "a"}`:                                                 false,
		`{"value": 2, "lessOrEquals": 2}`:                                                               true,
		`{"value": 1, "less": 2.5}`:                                                                     true,
		`{"value": "b", "greaterOrEquals": "B"}`:                                                        true,
		`{"field": "name", "exists": true}`:                                                             true,
		`{"field": "` + tlsAlias + `", "exists": "false"}`:                                              true,
		`{"anyOf": [{"field": "name", "equals": "x"}, {"field": "name", "equals": "stapp"}]}`:           true,
		`{"ALLOF": [{"field": "name", "EQUALS": "stapp"}]}`:                                             true,
		`{"not": {"field": "name", "equals": "stapp"}}`:                                                 false,
		`{"value": "[field('location')]", "equals": "uksouth"}`:                                         true,
		`{"field": "` + ipValues + `", "equals": "1.2.3.4"}`:                                            true,
		`{"count": {"value": [1, 2, 3], "where": {"value": "[current()]", "greater": 1}}, "equals": 2}`: true,
	} {
		if holds(t, condition, nil) != want {
			t.Errorf("%s is not %v", condition, want)
		}
	}
}

func TestConditionsAzureRefuses(t *testing.T) {
	for condition, message := range map[string]string{
		`"equals"`:                        "a condition is an object, not a string",
		`{"allOf": {}}`:                   "allOf takes an array of conditions",
		`{"field": "name", "equal": "x"}`: "'equal' is not an operator",
		`{"field": "name"}`:               "a condition takes one operator, not 0",
		`{"field": "name", "equals": "x", "notEquals": "y"}`: "takes one operator, not 2",
		`{"equals": "x"}`: "a condition needs field, value or count",
		`{"field": "[createArray()]", "equals": "x"}`:          "field names a field, not an array",
		`{"field": "name", "like": "*a*"}`:                     "like and notLike take one",
		`{"field": "name", "in": "x"}`:                         "in and notIn take an array",
		`{"field": "name", "exists": "maybe"}`:                 "exists takes true or false",
		`{"count": [], "equals": 1}`:                           "count is an object",
		`{"count": {}, "equals": 1}`:                           "count takes a field or a value",
		`{"count": {"field": "[createArray()]"}, "equals": 1}`: "count.field names an alias",
		`{"count": {"value": [], "name": "a-b"}, "equals": 1}`: "a count's name is letters and digits",
		`{"value": "[current()]", "equals": 1}`:                "current() is for the where of a count",
		`{"value": "[parameters('nope')]", "equals": 1}`:       "does not declare",
	} {
		_, err := checkWith(t, condition, nil, "", nil)
		inputError(t, err, message)
	}
}

func TestAMisplacedConditionIsPlacedInTheFile(t *testing.T) {
	_, err := checkWith(t, `{"allOf": [{"field": "name"}]}`, nil, "", nil)
	inputError(t, err, "file.json:3:1 (if.allOf[0])")
}

func TestWhatAzureFailsOnInAConditionIsAFailure(t *testing.T) {
	_, err := checkWith(t, `{"count": {"value": "abc"}, "equals": 1}`, nil, "", nil)
	failed(t, err, "gives a string, not an array")
	_, err = checkWith(t, `{"field": "name", "less": 3}`, nil, "", nil)
	failed(t, err, "compares two numbers or two strings")
}

func TestATraceRecordsEachConditionWithItsPlace(t *testing.T) {
	trace := []Step{}
	if _, err := checkWith(t, `{"allOf": [{"field": "name", "equals": "stapp"}, {"value": "[field('name')]", "notEquals": "x"}]}`,
		nil, "", &trace); err != nil {
		t.Fatal(err)
	}
	if len(trace) != 2 || trace[0].ShownPath() != "if.allOf[0]" || trace[1].ShownPath() != "if.allOf[1]" {
		t.Fatalf("%+v", trace)
	}
	if trace[0].Condition != "field name equals stapp" || trace[0].Value != "stapp" || !trace[0].Result ||
		trace[1].Condition != "value [field('name')] notEquals x" || trace[0].Where != "file.json:3:1" {
		t.Errorf("%+v", trace)
	}
}

func TestATraceNumbersTheMembersOfACount(t *testing.T) {
	trace := []Step{}
	condition := `{"count": {"field": "` + nsgRules + `", "where": {"field": "` + nsgRules + `.access", "equals": "Allow"}}, "equals": 1}`
	result, err := checkWith(t, condition, nsg(t, "Allow", "Deny"), "", &trace)
	if err != nil || !result {
		t.Fatalf("%v %v", result, err)
	}
	shown := []string{}
	for _, step := range trace {
		shown = append(shown, step.ShownPath())
	}
	if strings.Join(shown, "|") != "if.count.where (member 1)|if.count.where (member 2)|if" ||
		trace[2].Condition != "count of "+nsgRules+" equals 1" {
		t.Errorf("%v %s", shown, trace[2].Condition)
	}
}

func TestCurrentWithNoNameInANestedCountIsRefused(t *testing.T) {
	inner := `{"count": {"value": [1], "where": {"value": "[current()]", "equals": 1}}, "equals": 1}`
	_, err := checkWith(t, `{"count": {"value": [1], "where": `+inner+`}, "equals": 1}`, nil, "", nil)
	inputError(t, err, "for a count that is not nested")
}

func TestCurrentNamesACountByItsNameOrAlias(t *testing.T) {
	byName := `{"count": {"value": ["a"], "name": "outer", "where": {"value": "[current('OUTER')]", "equals": "a"}}, "equals": 1}`
	if !holds(t, byName, nil) {
		t.Error("by name")
	}
	byAlias := `{"count": {"field": "` + nsgRules + `", "where": {"value": "[current('` + nsgRules +
		`').properties.access]", "equals": "Allow"}}, "equals": 1}`
	if !holds(t, byAlias, nsg(t, "Allow")) {
		t.Error("by alias")
	}
}

func TestCurrentOfAnAliasOutsideItsCountIsRefused(t *testing.T) {
	condition := `{"count": {"value": [1], "name": "a", "where": {"value": "[current('` + nsgRules + `.access')]", "equals": 1}}, "equals": 1}`
	_, err := checkWith(t, condition, nsg(t, "Allow"), "", nil)
	inputError(t, err, "names no count it is inside")
}

func TestCurrentOfANestedArrayInsideItsCountIsAList(t *testing.T) {
	resource := obj(t, `{"type": "`+nsgType+`", "name": "nsg", "properties": {"securityRules": [`+
		`{"properties": {"destinationPortRanges": ["22", "80"]}}]}}`)
	condition := `{"count": {"field": "` + nsgRules + `", "where": {"value": "[length(current('` + nsgRules +
		`.destinationPortRanges[*]'))]", "equals": 2}}, "equals": 1}`
	if !holds(t, condition, resource) {
		t.Error("the nested array")
	}
	scalar := `{"count": {"field": "` + nsgRules + `", "where": {"value": "[current('` + nsgRules +
		`.access')]", "equals": null}}, "equals": 1}`
	if !holds(t, scalar, resource) {
		t.Error("a property the member does not have")
	}
}

func TestScopeFunctionsReadTheResourceRequestAndAssignment(t *testing.T) {
	for _, condition := range []string{
		`{"value": "[resourceGroup().name]", "equals": "rg-app"}`,
		`{"value": "[subscription().id]", "equals": "/subscriptions/` + testSubscription + `"}`,
		`{"value": "[subscription().subscriptionId]", "equals": "` + testSubscription + `"}`,
		`{"value": "[policy().definitionId]", "equals": "d"}`,
		`{"value": "[utcNow()]", "equals": "2026-12-01T10:00:00.0000000Z"}`,
	} {
		if !holds(t, condition, nil) {
			t.Errorf("%s", condition)
		}
	}
	result, err := checkWith(t, `{"value": "[requestContext().apiVersion]", "equals": "2023-01-01"}`, nil,
		`{"apiVersion": "2023-01-01"}`, nil)
	if err != nil || !result {
		t.Errorf("requestContext: %v %v", result, err)
	}
}

func TestScopeFunctionsNeedAnID(t *testing.T) {
	bare := obj(t, `{"type": "`+storageType+`", "name": "st"}`)
	_, err := checkWith(t, `{"value": "[resourceGroup().name]", "equals": "x"}`, bare, "", nil)
	inputError(t, err, "resourceGroup")
	_, err = checkWith(t, `{"value": "[subscription().id]", "equals": "x"}`, bare, "", nil)
	inputError(t, err, "subscription")
}

func TestApplicabilityTakesConditionsOnOtherFieldsAsTrue(t *testing.T) {
	found, _ := ResourceFrom(storage(t, "{}"), "")
	context := &Context{Resource: found, Catalogue: sharedCatalogue(t), Parameters: object{}, Now: testNow}
	counted := NewConditions(context, nil, map[string]bool{"type": true}, nil)
	rule := `{"allOf": [{"field": "type", "equals": "` + storageType + `"}, {"not": {"field": "name", "equals": "stapp"}}, ` +
		`{"value": 1, "equals": 2}, {"count": {"value": []}, "equals": 5}]}`
	if result, err := counted.Test(doc(t, rule), []any{"if"}, false); err != nil || !result {
		t.Errorf("%v %v", result, err)
	}
	if result, _ := counted.Test(doc(t, `{"not": {"field": "type", "equals": "`+storageType+`"}}`), []any{"if"}, false); result {
		t.Error("a not on a counted field decides")
	}
}

package logicapps

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Twins of the Python's tests/microsoft/logicapps/test_checks.py, on the same fixtures
// (testdata, written by the Python from its tests/fakes/logicapps.py).

const schemaAddress = "https://schema.management.azure.com/providers/Microsoft.Logic/schemas/2016-06-01/workflowdefinition.json#"

// put is node with value at path (keys, and item numbers), a key that is new added last.
func put(node, value any, path ...any) any {
	if len(path) == 0 {
		return value
	}
	switch held := node.(type) {
	case yamltext.Ordered:
		key := path[0].(string)
		inside, _ := held.Get(key)
		return held.Set(key, put(inside, value, path[1:]...))
	case []any:
		held[path[0].(int)] = put(held[path[0].(int)], value, path[1:]...)
		return held
	}
	panic(fmt.Sprintf("nothing to put %v into in %T", path, node))
}

// dropped is node without the key at path.
func dropped(node any, path ...string) any {
	held := node.(yamltext.Ordered)
	if len(path) == 1 {
		return held.Delete(path[0])
	}
	inside, _ := held.Get(path[0])
	return held.Set(path[0], dropped(inside, path[1:]...))
}

// fake is a fixture as the Python tests hold it: a document to change before it is read.
func fake(t testing.TB, name string) any {
	t.Helper()
	return decoded(t, fixture(t, name))
}

// docOf is a document as the Python tests' doc() reads one: written as JSON, then parsed.
func docOf(t testing.TB, document any, name string) Document {
	t.Helper()
	return parsed(t, jsontext.Dumps(document, 0), name)
}

func parsed(t testing.TB, text, name string) Document {
	t.Helper()
	document, err := Parse(text, "<string>", name)
	if err != nil {
		t.Fatal(err)
	}
	return document
}

// dispatcher is a code view workflow whose one action dispatches to target (or does
// nothing, with none).
func dispatcher(t testing.TB, target string) any {
	t.Helper()
	actions := "{}"
	if target != "" {
		actions = `{"Call": {"type": "Workflow", "inputs": {"host": {"workflow": {"id":
			"/subscriptions/x/resourceGroups/y/providers/Microsoft.Logic/workflows/` + target + `"}}}}}`
	}
	return decoded(t, `{"definition": {"triggers": {}, "actions": `+actions+`}, "parameters": {}}`)
}

func statusOf(t *testing.T, document any, name string, supplied ...string) ParameterStatus {
	t.Helper()
	for _, status := range ParameterStatuses(docOf(t, document, ""), supplied) {
		if status.Name == name {
			return status
		}
	}
	t.Fatalf("no parameter %s", name)
	return ParameterStatus{}
}

func rulesIn(findings []Finding) []string {
	rules := []string{}
	for _, finding := range findings {
		rules = append(rules, finding.Rule)
	}
	return rules
}

func rulesFor(t *testing.T, document any, options CheckOptions) []string {
	t.Helper()
	return rulesIn(Check(docOf(t, document, ""), options))
}

// startingWith is the findings whose rule starts with prefix.
func startingWith(findings []Finding, prefix string) []Finding {
	var kept []Finding
	for _, finding := range findings {
		if strings.HasPrefix(finding.Rule, prefix) {
			kept = append(kept, finding)
		}
	}
	return kept
}

// lineOf is the line of text a finding is placed on, less the space around it.
func lineOf(t *testing.T, text string, finding Finding) string {
	t.Helper()
	lines := strings.Split(text, "\n")
	if finding.Line < 1 || finding.Line > len(lines) {
		t.Fatalf("%s is placed on line %d of %d", finding.Rule, finding.Line, len(lines))
	}
	return strings.TrimSpace(lines[finding.Line-1])
}

func expect(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

// Parameter status ----------------------------------------------------------------------

func TestAWrapperValueSatisfiesItsDeclaration(t *testing.T) {
	status := statusOf(t, fake(t, "code-view.json"), "ticket_prefix")
	if !status.Satisfied || status.SatisfiedBy != "wrapper" {
		t.Errorf("%+v", status)
	}
}

func TestConnectionsIsAlwaysSatisfiedSinceTheDeploymentToolGeneratesIt(t *testing.T) {
	expect(t, statusOf(t, fake(t, "code-view.json"), "$connections").SatisfiedBy, "generated")
}

func TestADeclarationWithNoValueAnywhereIsUnsatisfiedAndNamed(t *testing.T) {
	status := statusOf(t, dropped(fake(t, "code-view.json"), "parameters", "ticket_prefix"), "ticket_prefix")
	if status.Satisfied || status.SatisfiedBy != "none" || !strings.Contains(status.Reason, "code-view") {
		t.Errorf("%+v", status)
	}
}

func TestADefaultValueOrASuppliedNameSatisfiesIt(t *testing.T) {
	defaulted := put(fake(t, "bare.json"), "SIR", "parameters", "ticket_prefix", "defaultValue")
	expect(t, statusOf(t, defaulted, "ticket_prefix").SatisfiedBy, "default")
	expect(t, statusOf(t, fake(t, "bare.json"), "ticket_prefix", "ticket_prefix").SatisfiedBy, "supplied")
}

func TestAWrapperNeverSatisfiesASecureParameter(t *testing.T) {
	status := statusOf(t, fake(t, "secure-code-view.json"), "api_secret")
	if !status.Secure || status.Satisfied || !strings.Contains(status.Reason, "secret stays out") {
		t.Errorf("%+v", status)
	}
}

func TestABareDefinitionsDeclarationsAreNotReadAsValues(t *testing.T) {
	status := statusOf(t, fake(t, "bare.json"), "ticket_prefix")
	if status.Satisfied || !strings.Contains(status.Reason, "bare definition") {
		t.Errorf("%+v", status)
	}
}

// The offline check ---------------------------------------------------------------------

func TestACompleteDefinitionHasNoErrors(t *testing.T) {
	expect(t, rulesFor(t, fake(t, "code-view.json"), CheckOptions{Connections: []string{"servicenow", "azuresentinel"}}), []string{})
}

func TestEveryRuleFiresOnTheDefinitionThatBreaksIt(t *testing.T) {
	wired := []string{"x"}
	unvalued := dropped(fake(t, "code-view.json"), "parameters", "ticket_prefix")
	expect(t, rulesFor(t, unvalued, CheckOptions{Connections: wired}), []string{"parameter-has-no-value"})
	for rule, found := range map[string][]string{
		"supplied-parameter-not-declared": rulesFor(t, fake(t, "code-view.json"), CheckOptions{Supplied: []string{"nope"}, Connections: wired}),
		"connections-not-declared":        rulesFor(t, fake(t, "arm-resource.json"), CheckOptions{Connections: []string{"servicenow"}}),
		"callback-trigger-not-found":      rulesFor(t, fake(t, "code-view.json"), CheckOptions{Connections: wired, CallbackTrigger: callbackNamed("When")}),
	} {
		if !strings.Contains(strings.Join(found, " "), rule) {
			t.Errorf("no %s in %v", rule, found)
		}
	}
	expect(t, rulesFor(t, fake(t, "code-view.json"), CheckOptions{Connections: wired, CallbackTrigger: callbackNamed("manual")}), []string{})
}

func TestWarningsForWhatDeploysThenSurprises(t *testing.T) {
	expect(t, rulesFor(t, fake(t, "code-view.json"), CheckOptions{}), []string{"connections-unwired"})
	empty := decoded(t, `{"definition": {"parameters": {}}, "parameters": {}}`)
	expect(t, rulesFor(t, empty, CheckOptions{}), []string{"no-trigger", "no-actions"})
}

func TestErrorsComeBeforeWarnings(t *testing.T) {
	findings := Check(docOf(t, dropped(fake(t, "code-view.json"), "parameters", "ticket_prefix"), ""), CheckOptions{})
	var severities []string
	for _, finding := range findings {
		severities = append(severities, finding.Severity)
	}
	expect(t, severities, []string{"error", "warning"})
}

// A name is shown as Python's repr writes it, and a type as it is given: empty when it is
// empty, None when there is none or it is not text.
func TestNamesAndTypesAreShownAsThePythonShowsThem(t *testing.T) {
	document := parsed(t, `{"parameters": {"it's": {"type": ""}, "plain": {"type": 5}, "q\"uote": {}}, "triggers": {"t": {}}, "actions": {"a": {}}}`, "")
	var messages []string
	for _, finding := range Check(document, CheckOptions{Supplied: []string{"new\nline"}, CallbackTrigger: callbackNamed("it's")}) {
		messages = append(messages, finding.Message)
	}
	expect(t, messages, []string{
		`parameter "it's" () has no value: no defaultValue, and a bare definition has no wrapper values`,
		`parameter 'plain' (None) has no value: no defaultValue, and a bare definition has no wrapper values`,
		`parameter 'q"uote' (None) has no value: no defaultValue, and a bare definition has no wrapper values`,
		`parameter 'new\nline' is supplied but not declared: the definition is the contract, and values only fill it`,
		`callback trigger "it's" is not in the definition (triggers: t)`,
	})
	if _, err := DeployOrder([]Document{parsed(t, `{}`, "it's"), parsed(t, `{}`, "it's")}); err == nil || err.Error() != `two definitions are both called "it's"` {
		t.Errorf("%v", err)
	}
}

// The action rules, through check -------------------------------------------------------

func TestTheActionRulesRunAsPartOfTheCheck(t *testing.T) {
	expect(t, rulesFor(t, fake(t, "ordered.json"), CheckOptions{}), []string{})
	broken := put(fake(t, "ordered.json"), decoded(t, `{"Keep": ["Succeeded"]}`), "definition", "actions", "Done", "runAfter")
	found := Check(docOf(t, broken, "router"), CheckOptions{})
	if len(found) != 1 || found[0].Workflow != "router" || found[0].Rule != "runafter-not-sibling" {
		t.Errorf("%+v", found)
	}
}

func TestEachActionProblemIsPlacedWhereItIs(t *testing.T) {
	for _, shape := range []string{"code-view", "arm", "bare"} {
		t.Run(shape, func(t *testing.T) {
			actions := get(get(fake(t, "ordered.json"), "definition"), "actions")
			actions = put(actions, decoded(t, `{"Keep": ["Succeeded"]}`), "Done", "runAfter")
			actions = put(actions, decoded(t, `{"type": "Compose", "inputs": {"name": "@items('Elsewhere')"}}`),
				"Each", "actions", "Decide", "else", "actions", "No")
			actions = put(actions, decoded(t, `{"type": "Until"}`), "Each", "actions", "Route", "cases", "b", "actions", "CaseB")
			definition := yamltext.Ordered{{Key: "triggers", Value: decoded(t, `{"manual": {"type": "Request"}}`)}, {Key: "actions", Value: actions}}
			document := map[string]any{
				"bare":      definition,
				"code-view": yamltext.Ordered{{Key: "definition", Value: definition}},
				"arm":       yamltext.Ordered{{Key: "properties", Value: yamltext.Ordered{{Key: "definition", Value: definition}}}},
			}[shape]
			text := jsontext.Dumps(document, 2)
			found := ActionFindings(parsed(t, text, ""))
			var placed [][2]string
			for _, finding := range found {
				placed = append(placed, [2]string{finding.Rule, lineOf(t, text, finding)})
			}
			expect(t, placed, [][2]string{
				{"runafter-not-sibling", `"Keep": [`},
				{"action-shape", `"CaseB": {`},
				{"item-outside-iteration", `"name": "@items('Elsewhere')"`},
			})
			if line := strings.Split(text, "\n")[found[0].Line-1]; line[found[0].Column-1] != '"' {
				t.Errorf("column %d of %q is not where the key starts", found[0].Column, line)
			}
		})
	}
}

// Connections ---------------------------------------------------------------------------

func TestConnectionsAreReadWithTheirIDsAndManagedIdentity(t *testing.T) {
	found := map[string]Connection{}
	for _, connection := range ConnectionsOf(docOf(t, fake(t, "code-view.json"), "")) {
		found[connection.Key] = connection
	}
	servicenow := found["servicenow"]
	if servicenow.ConnectionName != "api-servicenow" || !strings.HasSuffix(servicenow.ConnectionID, "/connections/api-servicenow") ||
		!servicenow.ManagedIdentity() || found["azuresentinel"].ManagedIdentity() {
		t.Errorf("%+v", found)
	}
}

func TestABareDefinitionResolvesNoConnections(t *testing.T) {
	if found := ConnectionsOf(docOf(t, fake(t, "bare.json"), "")); len(found) != 0 {
		t.Errorf("%+v", found)
	}
}

func referencesByKey(t *testing.T, document any) map[string]ConnectionReference {
	t.Helper()
	found := map[string]ConnectionReference{}
	for _, reference := range ConnectionReferences(docOf(t, document, "")) {
		found[reference.Key] = reference
	}
	return found
}

func TestReferencesAreFoundInTriggersAndNestedActions(t *testing.T) {
	found := referencesByKey(t, fake(t, "references.json"))
	if len(found) != 2 {
		t.Fatalf("%+v", found)
	}
	expect(t, found["azuresentinel"].UsedBy, []string{"triggers/Incident"})
	expect(t, found["servicenow"].UsedBy, []string{"Outer/Find"})
	for key, reference := range found {
		if reference.Wired == nil || !*reference.Wired {
			t.Errorf("%s is not wired", key)
		}
	}
}

func TestAKeyTheWrapperDoesNotWireIsFlagged(t *testing.T) {
	mismatched := fake(t, "references.json")
	wired := get(get(get(mismatched, "parameters"), "$connections"), "value")
	renamed := put(dropped(wired, "servicenow"), get(wired, "servicenow"), "service-now")
	mismatched = put(mismatched, renamed, "parameters", "$connections", "value")
	if reference := referencesByKey(t, mismatched)["servicenow"]; reference.Wired == nil || *reference.Wired {
		t.Errorf("%+v", reference)
	}
}

func TestABareDefinitionLeavesWiredUnknown(t *testing.T) {
	found := referencesByKey(t, get(fake(t, "references.json"), "definition"))
	if len(found) == 0 {
		t.Fatal("no references")
	}
	for key, reference := range found {
		if reference.Wired != nil {
			t.Errorf("%s is said to be wired or not: %v", key, *reference.Wired)
		}
	}
}

func TestEachKeyIsCountedOncePerAction(t *testing.T) {
	twice := put(fake(t, "references.json"), "@parameters('$connections')['servicenow']['connectionId']",
		"definition", "actions", "Outer", "actions", "Find", "inputs", "path")
	expect(t, referencesByKey(t, twice)["servicenow"].UsedBy, []string{"Outer/Find"})
}

// Deploy order --------------------------------------------------------------------------

type placedStep struct {
	workflow  string
	tier      int
	dependsOn string
}

func orderOf(t *testing.T, documents ...Document) map[string]placedStep {
	t.Helper()
	steps, err := DeployOrder(documents)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]placedStep{}
	for _, step := range steps {
		found[step.Workflow] = placedStep{step.Workflow, step.Tier, strings.Join(step.DependsOn, ",")}
	}
	return found
}

func TestALeafDeploysFirstItsCallerNextAndThatCallersCallerLast(t *testing.T) {
	steps, err := DeployOrder([]Document{
		docOf(t, dispatcher(t, "dispatcher"), "router"),
		docOf(t, dispatcher(t, ""), "handler"),
		docOf(t, dispatcher(t, "handler"), "dispatcher"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var found []placedStep
	for _, step := range steps {
		found = append(found, placedStep{step.Workflow, step.Tier, strings.Join(step.DependsOn, ",")})
	}
	expect(t, found, []placedStep{{"handler", 0, ""}, {"dispatcher", 1, "handler"}, {"router", 2, "dispatcher"}})
}

func TestADispatchCycleHasNoOrder(t *testing.T) {
	_, err := DeployOrder([]Document{docOf(t, dispatcher(t, "beta"), "alpha"), docOf(t, dispatcher(t, "alpha"), "beta")})
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("%v", err)
	}
}

func TestMerelyNamingASiblingIsNotDispatchingToIt(t *testing.T) {
	watchdog := decoded(t, `{"definition": {"actions": {"Probe": {"type": "Http", "inputs": {"uri":
		"https://management.azure.com/providers/Microsoft.Logic/workflows/handler/runs"}}}}, "parameters": {}}`)
	steps := orderOf(t, docOf(t, dispatcher(t, ""), "handler"), docOf(t, watchdog, "watchdog"))
	expect(t, steps["watchdog"], placedStep{"watchdog", 0, ""})
}

func TestADispatchInsideASwitchCaseCounts(t *testing.T) {
	call := get(get(get(dispatcher(t, "handler"), "definition"), "actions"), "Call")
	switcher := put(decoded(t, `{"definition": {"actions": {"Route": {"type": "Switch", "cases": {"mde": {"actions": {}}}}}}, "parameters": {}}`),
		call, "definition", "actions", "Route", "cases", "mde", "actions", "Call")
	steps := orderOf(t, docOf(t, switcher, "switcher"), docOf(t, dispatcher(t, ""), "handler"))
	expect(t, steps["switcher"].dependsOn, "handler")
}

func TestWorkflowIDsMatchCaseInsensitivelyAndNamesMustBeUnique(t *testing.T) {
	steps := orderOf(t, docOf(t, dispatcher(t, "HANDLER"), "caller"), docOf(t, dispatcher(t, ""), "handler"))
	expect(t, steps["caller"].dependsOn, "handler")
	_, err := DeployOrder([]Document{docOf(t, fake(t, "bare.json"), "same"), docOf(t, fake(t, "bare.json"), "same")})
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "both called 'same'") {
		t.Errorf("%v", err)
	}
}

// Compare -------------------------------------------------------------------------------

func TestADefinitionEqualsItselfAcrossShapes(t *testing.T) {
	if found := Compare(docOf(t, fake(t, "code-view.json"), ""), docOf(t, fake(t, "code-view.json"), ""), false); len(found) != 0 {
		t.Errorf("%+v", found)
	}
	properties := get(fake(t, "arm-resource.json"), "properties")
	codeView := yamltext.Ordered{{Key: "definition", Value: get(properties, "definition")}, {Key: "parameters", Value: get(properties, "parameters")}}
	if found := Compare(docOf(t, codeView, ""), docOf(t, fake(t, "arm-resource.json"), ""), true); len(found) != 0 {
		t.Errorf("%+v", found)
	}
}

func TestChangesAdditionsAndRemovalsAreReportedByJSONPath(t *testing.T) {
	changed := put(fake(t, "code-view.json"), "other", "definition", "actions", "Compose", "inputs")
	changed = put(changed, decoded(t, `{"type": "Compose"}`), "definition", "actions", "New")
	changed = dropped(changed, "definition", "contentVersion")
	found := map[string]string{}
	for _, difference := range Compare(docOf(t, fake(t, "code-view.json"), ""), docOf(t, changed, ""), false) {
		found[difference.Path] = difference.Change
	}
	expect(t, found, map[string]string{
		"definition.actions.Compose.inputs": "changed",
		"definition.actions.New":            "added",
		"definition.contentVersion":         "missing",
	})
}

func TestArraysAreComparedByIndexAndValuesOptionally(t *testing.T) {
	left := docOf(t, fake(t, "code-view.json"), "")
	longer := fake(t, "code-view.json")
	values := get(get(get(longer, "parameters"), "category_map"), "value").([]any)
	longer = put(longer, append(values, decoded(t, `{"contains": "Phish", "value": "Phishing"}`)), "parameters", "category_map", "value")
	right := docOf(t, longer, "")
	if found := Compare(left, right, false); len(found) != 0 {
		t.Errorf("%+v", found)
	}
	found := Compare(left, right, true)
	if len(found) != 1 || found[0].Path != "parameters.category_map.value[1]" || found[0].Change != "added" {
		t.Errorf("%+v", found)
	}
}

// A number is compared and written back as Python's json reads and writes it: 1.50 is
// 1.5 and 1E2 is 100.0, which are floats, and so not the whole numbers 1 and 100.
func TestNumbersAreComparedAndWrittenAsPythonDoes(t *testing.T) {
	wrap := func(numbers string) Document {
		return parsed(t, `{"definition": {"parameters": {"n": {"type": "Array"}}}, "parameters": {"n": {"value": `+numbers+`}}}`, "")
	}
	left := wrap(`[1.50, 1E2, 1.0, 100, -0, 0.1, 1e16, 123456789012345678901234567890]`)
	if found := Compare(left, wrap(`[1.5, 100.0, 1.00, 100, 0, 1e-1, 10000000000000000.0, 123456789012345678901234567890]`), true); len(found) != 0 {
		t.Errorf("%+v", found)
	}
	var paths []string
	for _, difference := range Compare(left, wrap(`[1.5, 100, 1, 100.0, 0.0, 0.1, 10000000000000000, 123456789012345678901234567891]`), true) {
		paths = append(paths, difference.Path)
	}
	expect(t, paths, []string{"parameters.n.value[1]", "parameters.n.value[2]", "parameters.n.value[3]", "parameters.n.value[4]",
		"parameters.n.value[6]", "parameters.n.value[7]"})
	definition, added, err := WithParameterDefaults(left, false)
	if err != nil || added != 1 {
		t.Fatalf("%d %v", added, err)
	}
	want := `{"parameters": {"n": {"type": "Array", "defaultValue": [1.5, 100.0, 1.0, 100, 0, 0.1, 1e+16, 123456789012345678901234567890]}}}`
	expect(t, jsontext.Dumps(definition, 0), want)
}

// Lifting between estates ---------------------------------------------------------------

func TestDefaultsAreCopiedDownFromTheWrapper(t *testing.T) {
	definition, added, err := WithParameterDefaults(docOf(t, fake(t, "code-view.json"), ""), false)
	if err != nil || added != 3 {
		t.Fatalf("%d %v", added, err)
	}
	parameters := get(definition, "parameters")
	expect(t, get(get(parameters, "ticket_prefix"), "defaultValue"), any("SIR"))
	expect(t, fmtJSON(get(get(parameters, "retry_count"), "defaultValue")), "3")
	expect(t, fmtJSON(get(parameters, "$connections")), `{"type": "Object", "defaultValue": {}}`)
	// The result stands alone: a bare definition with nothing unsatisfied.
	for _, status := range ParameterStatuses(docOf(t, definition, ""), nil) {
		if !status.Satisfied {
			t.Errorf("%+v", status)
		}
	}
}

func TestDefaultsNeverCopyASecretAndRespectExistingOnes(t *testing.T) {
	definition, added, err := WithParameterDefaults(docOf(t, fake(t, "secure-code-view.json"), ""), false)
	if err != nil || added != 0 || has(get(get(definition, "parameters"), "api_secret"), "defaultValue") {
		t.Errorf("%d %v %s", added, err, fmtJSON(definition))
	}
	present := docOf(t, put(fake(t, "code-view.json"), "OLD", "definition", "parameters", "ticket_prefix", "defaultValue"), "")
	kept, _, _ := WithParameterDefaults(present, false)
	expect(t, get(get(get(kept, "parameters"), "ticket_prefix"), "defaultValue"), any("OLD"))
	forced, _, _ := WithParameterDefaults(present, true)
	expect(t, get(get(get(forced, "parameters"), "ticket_prefix"), "defaultValue"), any("SIR"))
}

func TestABareDefinitionHasNoValuesToCopy(t *testing.T) {
	if _, _, err := WithParameterDefaults(docOf(t, fake(t, "bare.json"), ""), false); !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "bare definition") {
		t.Errorf("%v", err)
	}
}

func TestReferencesAreRewrittenInOrderAndNothingElseChanges(t *testing.T) {
	text := `{"id": "/subscriptions/aaa/resourceGroups/rg-old/x", "keep": "rg-older"}`
	rewritten, err := RewriteReferences(text, [][2]string{{"/subscriptions/aaa", "/subscriptions/bbb"}, {"rg-old/", "rg-new/"}})
	if err != nil || rewritten != `{"id": "/subscriptions/bbb/resourceGroups/rg-new/x", "keep": "rg-older"}` {
		t.Errorf("%s %v", rewritten, err)
	}
	if _, err := RewriteReferences(text, [][2]string{{"", "x"}}); !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "something to find") {
		t.Errorf("%v", err)
	}
}

// Against Logic Apps' own schema, corrected ---------------------------------------------

const brokenActions = `{
	"Call": {"type": "Htpp", "inputs": {}},
	"Fetch": {"type": "Http", "inputs": {"retryPolicy": {"type": "never"}}}}`

func TestEachProblemIsPlacedWhereItIsInACodeViewExport(t *testing.T) {
	document := put(fake(t, "code-view.json"), decoded(t, brokenActions), "definition", "actions")
	text := jsontext.Dumps(document, 2)
	findings := startingWith(Check(parsed(t, text, "router"), CheckOptions{Schema: WDLSchema()}), "schema-")
	var placed [][2]string
	for _, finding := range findings {
		placed = append(placed, [2]string{finding.Rule, lineOf(t, text, finding)})
		if finding.Workflow != "router" || finding.Column == 0 {
			t.Errorf("%+v", finding)
		}
	}
	expect(t, placed, [][2]string{
		{"schema-one-of", `"type": "Htpp",`},
		{"schema-enum", `"type": "never"`},
		{"schema-required", `"inputs": {`}, // an HTTP call's method
		{"schema-required", `"inputs": {`}, // and its uri
	})
	if !strings.HasPrefix(findings[0].Message, "actions.Call.type: Htpp is not one of") {
		t.Errorf("%s", findings[0].Message)
	}
}

func TestEachShapePlacesItsProblems(t *testing.T) {
	for shape, at := range map[string][]any{"bare": {}, "arm": {"properties", "definition"}} {
		t.Run(shape, func(t *testing.T) {
			document := fake(t, map[string]string{"bare": "bare.json", "arm": "arm-resource.json"}[shape])
			document = put(document, "1.0.0.0", append(at, "contentVersion")...)
			document = put(document, decoded(t, brokenActions), append(at, "actions")...)
			text := jsontext.Dumps(document, 1)
			var lines []string
			for _, finding := range startingWith(Check(parsed(t, text, ""), CheckOptions{Schema: WDLSchema()}), "schema-") {
				lines = append(lines, lineOf(t, text, finding))
			}
			expect(t, lines, []string{`"type": "Htpp",`, `"type": "never"`, `"inputs": {`, `"inputs": {`})
		})
	}
}

func TestAValueATemplateHasYetToFillInIsPassedOver(t *testing.T) {
	text := `{"$schema": "` + schemaAddress + `", "contentVersion": "1.0.0.0", ` +
		`"actions": {"Fetch": {"type": "Http", ` +
		`"inputs": {"method": "GET", "uri": "${uri}", "retryPolicy": {"type": "${retry_type}"}}}, ` +
		`"${name}": {"type": "Htpp"}, "Other": {"type": "Htpp"}}}`
	findings := startingWith(Check(parsed(t, text, ""), CheckOptions{Schema: WDLSchema()}), "schema-")
	other := strings.Index(text, "Other")
	want := Finding{Severity: "error", Rule: "schema-one-of", Source: "<string>", Line: 1, Column: other + strings.Index(text[other:], "Htpp")}
	if len(findings) != 1 || !strings.HasPrefix(findings[0].Message, "actions.Other.typ") {
		t.Fatalf("%+v", findings)
	}
	want.Message = findings[0].Message
	expect(t, findings[0], want)
}

func TestATokenAcrossLinesInTextLeavesProblemsUnplaced(t *testing.T) {
	text := `{"actions": {"Call": {"type": "Htpp", "inputs": "${join(",` + "\n" + `", x)}"}}}`
	findings := startingWith(Check(parsed(t, text, ""), CheckOptions{Schema: WDLSchema()}), "schema-")
	if !strings.Contains(strings.Join(rulesIn(findings), " "), "schema-one-of") {
		t.Errorf("%v", rulesIn(findings))
	}
	for _, finding := range findings {
		if finding.Line != 0 || finding.Column != 0 {
			t.Errorf("placed: %+v", finding)
		}
	}
}

func TestWithoutASchemaNothingIsPlaced(t *testing.T) {
	findings := Check(docOf(t, fake(t, "bare.json"), ""), CheckOptions{})
	if len(findings) == 0 {
		t.Fatal("no findings")
	}
	for _, finding := range findings {
		if finding.Line != 0 || finding.Column != 0 {
			t.Errorf("placed: %+v", finding)
		}
	}
}

// Expressions ---------------------------------------------------------------------------

const expressionActions = `{
	"Note": {"type": "Compose", "inputs": "@concat('a', )", "description": "@notes are not read(", "metadata": {"x": "@nor is this("}},
	"Loop": {"type": "Foreach", "foreach": "@body('Read')", "actions": {"Inner": {"type": "Compose", "inputs": "@concatt('a')"}}},
	"When": {"type": "If", "expression": {"and": [{"equals": ["@x(", 1]}]}, "actions": {},
		"else": {"actions": {"No": {"type": "Compose", "inputs": "Hi @{frobnicate()}"}}}},
	"Pick": {"type": "Switch", "expression": "@first(1)",
		"cases": {"A": {"case": "a", "actions": {"In": {"type": "Compose", "inputs": ["@x("]}}}},
		"default": {"actions": {"D": {"type": "Compose", "inputs": "@decodeBase64('a')"}}}}}`

// expressionRows is each expression finding of text: its rule, the value its message
// names, and the start of the line it is placed on.
func expressionRows(t *testing.T, text string) [][3]string {
	t.Helper()
	var rows [][3]string
	for _, finding := range startingWith(Check(parsed(t, text, "router"), CheckOptions{}), "expression-") {
		line := lineOf(t, text, finding)
		rows = append(rows, [3]string{finding.Rule, strings.Split(finding.Message, ":")[0], line[:min(12, len(line))]})
	}
	return rows
}

func TestEachExpressionAzureWouldRefuseIsPlacedWhereItIs(t *testing.T) {
	document := put(fake(t, "code-view.json"), decoded(t, `{"type": "Http", "inputs": {"uri": "@{parameters('u'}"}}`), "definition", "triggers", "Poll")
	document = put(document, decoded(t, expressionActions), "definition", "actions")
	document = put(document, decoded(t, `{"result": {"type": "String", "value": "@sbustring('a', 1)"}}`), "definition", "outputs")
	expect(t, expressionRows(t, jsontext.Dumps(document, 2)), [][3]string{
		{"expression-syntax", "triggers.Poll.inputs.uri", `"uri": "@{pa`},
		{"expression-syntax", "actions.Note.inputs", `"inputs": "@`},
		{"expression-unknown-function", "actions.Loop.actions.Inner.inputs", `"inputs": "@`},
		{"expression-syntax", "actions.When.expression.and[0].equals[0]", `"@x(",`},
		{"expression-unknown-function", "actions.When.else.actions.No.inputs", `"inputs": "H`},
		{"expression-syntax", "actions.Pick.cases.A.actions.In.inputs[0]", `"@x("`},
		{"expression-unknown-function", "outputs.result.value", `"value": "@s`},
		{"expression-deprecated", "actions.Pick.default.actions.D.inputs", `"inputs": "@`},
	})
}

func TestAnARMExportsExpressionsArePlacedToo(t *testing.T) {
	document := put(fake(t, "arm-resource.json"), decoded(t, `{"Call": {"type": "Compose", "inputs": "@a("}}`), "properties", "definition", "actions")
	expect(t, expressionRows(t, jsontext.Dumps(document, 1)), [][3]string{{"expression-syntax", "actions.Call.inputs", `"inputs": "@`}})
}

func TestATemplatesTokensAreTakenAsValues(t *testing.T) {
	text := `{"actions": {"Call": {"type": "Compose", "inputs": "@equals(${count}, 1)"}, ` +
		`"Join": {"type": "Compose", "inputs": "@{concat(${a} ${b})}"}, ` +
		`"${name}": {"type": "Compose", "inputs": "@concatt(1)"}}}`
	findings := startingWith(Check(parsed(t, text, ""), CheckOptions{}), "expression-")
	// Under a token: unplaced.
	if len(findings) != 1 || findings[0].Rule != "expression-unknown-function" || !strings.HasPrefix(findings[0].Message, "actions.T") || findings[0].Line != 0 {
		t.Errorf("%+v", findings)
	}
}

func TestADefinitionWithNoExpressionProblemsHasNoExpressionFindings(t *testing.T) {
	if found := ExpressionFindings(docOf(t, fake(t, "code-view.json"), "")); len(found) != 0 {
		t.Errorf("%+v", found)
	}
}

func TestStepsAndBranchesOfTheWrongShapeArePassedOver(t *testing.T) {
	text := `{"actions": {"Odd": 1, "When": {"type": "If", "else": 5, "actions": {"A": "@x("}}}}`
	if found := startingWith(Check(parsed(t, text, ""), CheckOptions{}), "expression-"); len(found) != 0 {
		t.Errorf("%+v", found)
	}
}

// A value changed from one kind to another is one change, at its own path, however much
// either holds; a workflow with no name is known by its file.
func TestKindsThatChangeAndWorkflowsWithNoName(t *testing.T) {
	left := parsed(t, `{"definition": {"a": {"z": 1, "b": [1]}, "c": [1, {"d": 2}], "e": null}}`, "")
	right := parsed(t, `{"definition": {"a": [{"b": [1], "z": 1}], "c": {"0": 1}, "e": null}}`, "")
	var found []string
	for _, difference := range Compare(left, right, true) {
		found = append(found, difference.Path+" "+difference.Change)
	}
	expect(t, found, []string{"definition.a changed", "definition.c changed"})
	if same := Compare(left, parsed(t, `{"definition": {"c": [1, {"d": 2}], "a": {"b": [1], "z": 1}}}`, ""), false); len(same) != 0 {
		t.Errorf("%+v", same)
	}
	first, second := parsed(t, `{}`, ""), parsed(t, `{}`, "")
	first.Source, second.Source = "a.json", "b.json"
	steps, err := DeployOrder([]Document{second, first})
	if err != nil || len(steps) != 2 || steps[0].Workflow != "a.json" || steps[1].Workflow != "b.json" {
		t.Errorf("%+v %v", steps, err)
	}
}

// Whether a path leads to a template's token is read as Python reads the path: a list's
// item and a text's character by number (from the end when it is negative), an object's
// value by its key, and nothing found where the path does not lead.
func TestAPathIsFollowedToATokenAsPythonFollowsIt(t *testing.T) {
	definition := decoded(t, `{"a": ["x", "TFTPL_TOKEN", {"TFTPL_TOKEN": 1}], "b": "TFTPL_TOKEN", "c": 5}`)
	cases := []struct {
		path []any
		want bool
	}{
		{[]any{"b"}, true}, {[]any{"a", 1}, true}, {[]any{"a", -2}, true}, {[]any{"a", 0}, false}, {[]any{"a", 3}, false},
		{[]any{"a", 2, "TFTPL_TOKEN"}, true}, {[]any{"a", "1"}, false}, {[]any{"b", 0}, false}, {[]any{"b", 0, 0, 0}, false},
		{[]any{"b", 99}, false}, {[]any{"b", "x"}, false}, {[]any{"c", 0}, false}, {[]any{"missing"}, false}, {[]any{0}, false},
		{[]any{"missing", "x_TFTPL_TOKEN_y"}, false}, {[]any{"x_TFTPL_TOKEN_y", "missing"}, true}, {[]any{}, false},
	}
	for _, found := range cases {
		if got := holdsToken(definition, found.path); got != found.want {
			t.Errorf("%v: got %v", found.path, got)
		}
	}
	if line, column := placeOf(nil, nil, false); line != 0 || column != 0 {
		t.Errorf("placed at %d:%d with no places", line, column)
	}
	expect(t, subject([]any{"actions", "a.b", 0, "c d", "e"}), `actions["a.b"][0]["c d"].e`)
}

// callbackNamed is a trigger's name to call back, as CheckOptions takes one.
func callbackNamed(name string) *string { return &name }

func TestACallbackTriggerNamedEmptyIsOneTheDefinitionHasNot(t *testing.T) {
	document := parsed(t, `{"triggers": {"manual": {"type": "Request"}}, "actions": {"a": {"type": "Compose", "inputs": 1}}}`, "")
	found := Check(document, CheckOptions{CallbackTrigger: callbackNamed("")})
	if len(found) != 1 || found[0].Message != "callback trigger '' is not in the definition (triggers: manual)" {
		t.Errorf("%+v", found)
	}
	if found := Check(document, CheckOptions{}); len(found) != 0 {
		t.Errorf("no callback trigger asked for: %+v", found)
	}
}

package logicapps

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// mocksOf is mocks by action name, each given as JSON text of its list of results.
func mocksOf(t testing.TB, results map[string]string) map[string][]yamltext.Ordered {
	t.Helper()
	mocks := map[string][]yamltext.Ordered{}
	for name, text := range results {
		mocks[name] = []yamltext.Ordered{}
		for _, item := range decoded(t, text).([]any) {
			mocks[name] = append(mocks[name], item.(yamltext.Ordered))
		}
	}
	return mocks
}

// ran runs a bare definition holding the actions given as JSON text.
func ran(t testing.TB, actions string, options SimulateOptions) (Simulation, error) {
	t.Helper()
	return Simulate(documentOf(t, bareWith(actions)), options)
}

// mustRun is ran, for a run that has to end.
func mustRun(t testing.TB, actions string, options SimulateOptions) Simulation {
	t.Helper()
	simulation, err := ran(t, actions, options)
	if err != nil {
		t.Fatal(err)
	}
	return simulation
}

// stepsOfRun is each step's action and status: "Read Succeeded".
func stepsOfRun(simulation Simulation) []string {
	found := []string{}
	for _, step := range simulation.Steps {
		found = append(found, step.Action+" "+step.Status)
	}
	return found
}

// outputsOf is the outputs of the first step of an action.
func outputsOf(t testing.TB, simulation Simulation, action string) any {
	t.Helper()
	for _, step := range simulation.Steps {
		if step.Action == action {
			return step.Outputs
		}
	}
	t.Fatalf("no step for %s", action)
	return nil
}

func handlerMocks(t testing.TB) map[string][]yamltext.Ordered {
	return mocksOf(t, map[string]string{
		"Read":   "[" + fixture(t, "read-result.json") + "]",
		"Create": "[" + fixture(t, "created-result.json") + "]",
	})
}

// A create handler, end to end ----------------------------------------------------------------

func TestAHandlerRunsWithItsCallsMockedAndShowsWhatItSends(t *testing.T) {
	result, err := Simulate(documentOf(t, fixture(t, "handler.json")), SimulateOptions{
		Trigger: decoded(t, `{"id": 42}`), Mocks: handlerMocks(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Workflow != "handler" || result.Status != "Succeeded" {
		t.Errorf("%s %s", result.Workflow, result.Status)
	}
	want := []string{"Read Succeeded", "Compose_the_ticket Succeeded", "Read_failed Skipped", "Create Succeeded"}
	if got := stepsOfRun(result); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v", got)
	}
	read, create := result.Steps[0], result.Steps[3]
	same(t, get(read.Inputs, "uri"), `"https://api.example.com/incidents/42"`)
	same(t, get(create.Inputs, "body"), `{"short_description": "SIR: PHISH REPORTED", "hosts": "web01, web02"}`)
	same(t, create.Outputs, `{"statusCode": 201, "body": {}}`)
	if read.Type != "Http" || result.Steps[2].Inputs != nil || result.Steps[2].Outputs != nil {
		t.Errorf("%+v %+v", read, result.Steps[2])
	}
}

func TestAFailedReadRunsTheFailurePathAndTerminateEndsTheRun(t *testing.T) {
	result, err := Simulate(documentOf(t, fixture(t, "handler.json")), SimulateOptions{
		Trigger: decoded(t, `{"id": 42}`),
		Mocks:   mocksOf(t, map[string]string{"Read": `[{"status": "failed"}]`, "Create": "[" + fixture(t, "created-result.json") + "]"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Read Failed", "Compose_the_ticket Skipped", "Read_failed Succeeded"}
	if got := stepsOfRun(result); result.Status != "Failed" || !reflect.DeepEqual(got, want) {
		t.Errorf("%s %v", result.Status, got)
	}
}

func TestAnExpressionErrorNamesTheActionItIsIn(t *testing.T) {
	emptyRead := `[{"status": "Succeeded", "outputs": {"statusCode": 200, "body": {"title": "x"}}}]`
	_, err := Simulate(documentOf(t, fixture(t, "handler.json")), SimulateOptions{
		Trigger: decoded(t, `{"id": 1}`), Mocks: mocksOf(t, map[string]string{"Read": emptyRead}),
	})
	fault := refused(t, err, "")
	if !strings.HasPrefix(fault.Error(), "Compose_the_ticket: join() of None") || fault.Action != "Compose_the_ticket" {
		t.Errorf("%s", fault)
	}
}

func TestACallOutWithNoMockCannotRun(t *testing.T) {
	_, err := Simulate(documentOf(t, fixture(t, "handler.json")), SimulateOptions{Trigger: decoded(t, `{"id": 1}`)})
	fault := refused(t, err, "")
	if fault.Error() != "Read: a Http action cannot run offline" || fault.Hint() != "give Read a mock result" {
		t.Errorf("%s (%s)", fault, fault.Hint())
	}
}

func TestAMockForAnActionThatIsNotThereIsRefused(t *testing.T) {
	_, err := Simulate(documentOf(t, fixture(t, "handler.json")), SimulateOptions{
		Mocks: mocksOf(t, map[string]string{"Raed": "[{}]", "Aead": "[{}]", "Read": "[{}]"}),
	})
	refused(t, err, "a mock for an action the definition does not have: ['Aead', 'Raed']")
}

func TestAMocksStatusMustBeOneTheEngineHas(t *testing.T) {
	_, err := Simulate(documentOf(t, fixture(t, "handler.json")), SimulateOptions{
		Trigger: decoded(t, `{"id": 1}`), Mocks: mocksOf(t, map[string]string{"Read": `[{"status": "Done"}]`}),
	})
	refused(t, err, "Read: a mock's status is one of Succeeded, Failed, Skipped, TimedOut, not 'Done'")
}

// Parameters ----------------------------------------------------------------------------------

func TestParametersComeFromTheWrapperThenTheDefaultsThenWhatIsGiven(t *testing.T) {
	codeView := documentOf(t, fixture(t, "code-view.json"))
	if prefix, _ := ParameterValues(codeView).Get("ticket_prefix"); prefix != "SIR" {
		t.Errorf("%v", prefix)
	}
	same(t, ParameterValues(documentOf(t, fixture(t, "handler.json"))), `{"ticket_prefix": "SIR"}`)
	if keys := ParameterValues(codeView).Keys(); !reflect.DeepEqual(keys, []string{"$connections", "ticket_prefix", "retry_count", "category_map"}) {
		t.Errorf("%v", keys)
	}
	result, err := Simulate(codeView, SimulateOptions{Parameters: objectOf(t, `{"ticket_prefix": "INC"}`)})
	if err != nil {
		t.Fatal(err)
	}
	same(t, outputsOf(t, result, "Compose"), `"INC"`)
}

// Ordering and skipping -----------------------------------------------------------------------

func TestActionsRunAfterWhatTheyNameWhateverOrderTheyAreDeclaredIn(t *testing.T) {
	result := mustRun(t, `{
		"Second": {"type": "Compose", "inputs": "@outputs('First')", "runAfter": {"First": ["Succeeded"]}},
		"First": {"type": "Compose", "inputs": 1}}`, SimulateOptions{})
	if stepsOfRun(result)[0] != "First Succeeded" {
		t.Errorf("%v", stepsOfRun(result))
	}
	same(t, outputsOf(t, result, "Second"), `1`)
}

func TestARunAfterCycleCannotRun(t *testing.T) {
	_, err := ran(t, `{
		"A": {"type": "Compose", "inputs": 1, "runAfter": {"B": ["Succeeded"]}},
		"B": {"type": "Compose", "inputs": 1, "runAfter": {"A": ["Succeeded"]}}}`, SimulateOptions{})
	if fault := refused(t, err, "in a cycle: ['A', 'B']"); fault.located {
		t.Errorf("%q is in no action", fault.Action)
	}
}

func TestAnUnhandledFailureFailsTheRunAndAHandledOneDoesNot(t *testing.T) {
	mocks := mocksOf(t, map[string]string{"Call": `[{"status": "TimedOut"}]`})
	if result := mustRun(t, `{"Call": {"type": "Http"}}`, SimulateOptions{Mocks: mocks}); result.Status != "Failed" {
		t.Error(result.Status)
	}
	handled := `{"Call": {"type": "Http"}, "Handle": {"type": "Compose", "inputs": "x", "runAfter": {"Call": ["TimedOut"]}}}`
	if result := mustRun(t, handled, SimulateOptions{Mocks: mocks}); result.Status != "Succeeded" {
		t.Error(result.Status)
	}
}

func TestAMockedAPIConnectionLeavesItsHostAlone(t *testing.T) {
	result := mustRun(t, `{"Find": {"type": "ApiConnection", "inputs": {
		"host": {"connection": {"name": "@parameters('$connections')['x']"}},
		"path": "/table/@{encodeURIComponent('incident')}"}}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Find": `[{"outputs": {"body": []}}]`})})
	same(t, result.Steps[0].Inputs, `{"path": "/table/incident"}`)
}

func TestEachRunOfAMockedActionTakesTheNextResultAndTheLastRepeats(t *testing.T) {
	result := mustRun(t, `{"Each": {"type": "Foreach", "foreach": "@createArray(1, 2, 3)",
		"actions": {"Call": {"type": "Http", "inputs": "@item()"}}}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Call": `[{"outputs": "first"}, {"outputs": "rest"}]`})})
	var calls []string
	for _, step := range result.Steps {
		if step.Action == "Each/Call" {
			calls = append(calls, written(t, step.Inputs)+" "+written(t, step.Outputs))
		}
	}
	if want := []string{`1 "first"`, `2 "rest"`, `3 "rest"`}; !reflect.DeepEqual(calls, want) {
		t.Errorf("%v", calls)
	}
}

// Data actions --------------------------------------------------------------------------------

func TestFilterSelectAndParseJSONWorkItemByItem(t *testing.T) {
	result := mustRun(t, `{
		"Parse": {"type": "ParseJson", "inputs": {"content": "[{\"n\": 1}, {\"n\": 2}, {\"n\": 3}]"}},
		"Keep": {"type": "Query", "inputs": {"from": "@body('Parse')", "where": "@greater(item()?['n'], 1)"},
			"runAfter": {"Parse": ["Succeeded"]}},
		"Pick": {"type": "Select", "inputs": {"from": "@body('Keep')", "select": {"value": "@item()?['n']"}},
			"runAfter": {"Keep": ["Succeeded"]}},
		"Pause": {"type": "Wait", "inputs": {"interval": {"count": 1, "unit": "Second"}}}}`, SimulateOptions{})
	same(t, outputsOf(t, result, "Keep"), `{"body": [{"n": 2}, {"n": 3}]}`)
	same(t, outputsOf(t, result, "Pick"), `{"body": [{"value": 2}, {"value": 3}]}`)
	if !strings.Contains(strings.Join(stepsOfRun(result), ","), "Pause Succeeded") {
		t.Errorf("%v", stepsOfRun(result))
	}
}

func TestDataAndContainersRefuseWhatTheEngineRefuses(t *testing.T) {
	for name, test := range map[string][2]string{
		"parse-json":   {`{"type": "ParseJson", "inputs": {"content": "{not json"}}`, "Parse JSON content is not JSON"},
		"query":        {`{"type": "Query", "inputs": {"from": "x", "where": "@true"}}`, "from is not an array"},
		"foreach":      {`{"type": "Foreach", "foreach": "@null", "actions": {}}`, "foreach is not an array"},
		"until":        {`{"type": "Until", "expression": "@true", "limit": {"count": 0}}`, "limit.count"},
		"unknown-type": {`{"type": "Mystery"}`, "a Mystery action cannot run offline"},
		"no-type":      {`{}`, "a typeless action cannot run offline"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ran(t, `{"Broken": `+test[0]+`}`, SimulateOptions{})
			if fault := refused(t, err, ""); !strings.HasPrefix(fault.Error(), "Broken: "+test[1]) {
				t.Errorf("%s", fault)
			}
		})
	}
}

// Containers ----------------------------------------------------------------------------------

func TestIfRunsOneBranchAndSwitchOneCase(t *testing.T) {
	actions := `{
		"Decide": {"type": "If", "expression": {"equals": ["@triggerBody()?['kind']", "mde"]},
			"actions": {"Yes": {"type": "Compose", "inputs": 1}},
			"else": {"actions": {"No": {"type": "Compose", "inputs": 2}}}},
		"Route": {"type": "Switch", "expression": "@triggerBody()?['kind']",
			"cases": {
				"Other": {"case": "other", "actions": {"Other_case": {"type": "Compose", "inputs": 3}}},
				"Mde": {"case": "mde", "actions": {"Mde_case": {"type": "Compose", "inputs": 4}}}},
			"default": {"actions": {"Fallback": {"type": "Compose", "inputs": 5}}}}}`
	for kind, want := range map[string]string{
		"mde": "Decide/Yes Succeeded,Decide Succeeded,Route/Mde_case Succeeded,Route Succeeded",
		"x":   "Decide/No Succeeded,Decide Succeeded,Route/Fallback Succeeded,Route Succeeded",
	} {
		result := mustRun(t, actions, SimulateOptions{Trigger: decoded(t, `{"kind": "`+kind+`"}`)})
		if got := strings.Join(stepsOfRun(result), ","); got != want {
			t.Errorf("%s: %s", kind, got)
		}
	}
}

func TestAContainerFailsWithAnUnhandledFailureInsideIt(t *testing.T) {
	result := mustRun(t, `{
		"Try": {"type": "Scope", "actions": {"Call": {"type": "Http"}}},
		"Catch": {"type": "Compose", "inputs": "caught", "runAfter": {"Try": ["Failed"]}}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Call": `[{"status": "Failed"}]`})})
	want := []string{"Try/Call Failed", "Try Failed", "Catch Succeeded"}
	if got := stepsOfRun(result); !reflect.DeepEqual(got, want) || result.Status != "Succeeded" { // the Catch handled the scope's failure
		t.Errorf("%s %v", result.Status, got)
	}
}

func TestAForeachFailsWhenAnyPassFails(t *testing.T) {
	result := mustRun(t, `{"Each": {"type": "Foreach", "foreach": "@createArray(1, 2)", "actions": {"Call": {"type": "Http"}}}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Call": `[{"status": "Succeeded"}, {"status": "Failed"}]`})})
	if steps := stepsOfRun(result); steps[len(steps)-1] != "Each Failed" {
		t.Errorf("%v", steps)
	}
}

func TestUntilRepeatsUntilItsConditionAndCountsFromZero(t *testing.T) {
	// An action inside an Until is read after it, and gives its last pass.
	result := mustRun(t, `{
		"Poll": {"type": "Until", "expression": "@equals(body('Read')?['state'], 'done')",
			"limit": {"count": 5, "timeout": "PT1H"},
			"actions": {
				"Read": {"type": "Http"},
				"Pass": {"type": "Compose", "inputs": "@iterationIndexes('Poll')", "runAfter": {"Read": ["Succeeded"]}}}},
		"After": {"type": "Compose", "inputs": "@body('Read')", "runAfter": {"Poll": ["Succeeded"]}}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Read": `[
			{"outputs": {"body": {"state": "busy"}}}, {"outputs": {"body": {"state": "busy"}}}, {"outputs": {"body": {"state": "done"}}}]`})})
	var passes []string
	for _, step := range result.Steps {
		if step.Action == "Poll/Pass" {
			passes = append(passes, written(t, step.Outputs))
		}
	}
	if !reflect.DeepEqual(passes, []string{"0", "1", "2"}) {
		t.Errorf("%v", passes)
	}
	same(t, outputsOf(t, result, "After"), `{"state": "done"}`)
}

func TestAnUntilThatNeverMeetsItsConditionStopsAtItsCount(t *testing.T) {
	result := mustRun(t, `{"Poll": {"type": "Until", "expression": "@false", "limit": {"count": 2, "timeout": "PT1H"},
		"actions": {"Tick": {"type": "Compose", "inputs": 1}}}}`, SimulateOptions{})
	want := []string{"Poll/Tick Succeeded", "Poll/Tick Succeeded", "Poll Succeeded"}
	if got := stepsOfRun(result); !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

// Actions that never run ----------------------------------------------------------------------

// statuses is a Compose, as JSON text, run after each action in after, however it ended,
// giving how each action in names ended.
func statuses(names, after []string) string {
	inputs := []string{}
	for _, name := range names {
		inputs = append(inputs, `"`+name+`": "@actions('`+name+`')?['status']"`)
	}
	runAfter := []string{}
	for _, before := range after {
		runAfter = append(runAfter, `"`+before+`": ["Succeeded", "Failed", "Skipped", "TimedOut"]`)
	}
	return `{"type": "Compose", "inputs": {` + strings.Join(inputs, ", ") + `}, "runAfter": {` + strings.Join(runAfter, ", ") + `}}`
}

func TestTheBranchAnIfDoesNotTakeIsSkippedAndCanBeRead(t *testing.T) {
	actions := `{
		"Decide": {"type": "If", "expression": "@equals(triggerBody()?['kind'], 'mde')",
			"actions": {"Yes": {"type": "Compose", "inputs": 1}},
			"else": {"actions": {"No": {"type": "Compose", "inputs": 2}}}},
		"Read": ` + statuses([]string{"Yes", "No"}, []string{"Decide"}) + `,
		"Whole": {"type": "Compose", "inputs": "@actions('No')", "runAfter": {"Read": ["Succeeded"]}}}`
	result := mustRun(t, actions, SimulateOptions{Trigger: decoded(t, `{"kind": "mde"}`)})
	same(t, outputsOf(t, result, "Read"), `{"Yes": "Succeeded", "No": "Skipped"}`)
	same(t, outputsOf(t, result, "Whole"), `{"name": "No", "status": "Skipped"}`)
	for _, step := range stepsOfRun(result) {
		if step == "Decide/No Skipped" { // it never ran, so it is no step
			t.Errorf("%v", stepsOfRun(result))
		}
	}
	other := mustRun(t, actions, SimulateOptions{Trigger: decoded(t, `{"kind": "x"}`)})
	same(t, outputsOf(t, other, "Read"), `{"Yes": "Skipped", "No": "Succeeded"}`)
}

func TestTheBodyOfAnActionInABranchNotTakenIsRefusedAsForAnySkippedAction(t *testing.T) {
	_, err := ran(t, `{
		"Decide": {"type": "If", "expression": "@false", "actions": {"Yes": {"type": "Compose", "inputs": 1}}},
		"Read": {"type": "Compose", "inputs": "@body('Yes')", "runAfter": {"Decide": ["Succeeded"]}}}`, SimulateOptions{})
	fault := refused(t, err, "")
	if !strings.HasPrefix(fault.Error(), "Read: outputs('Yes') of an action that gave none (Skipped)") {
		t.Errorf("%s", fault)
	}
}

func TestTheCasesASwitchDoesNotChooseAreSkippedAndSoIsItsDefault(t *testing.T) {
	actions := `{
		"Route": {"type": "Switch", "expression": "@triggerBody()?['kind']",
			"cases": {
				"Mde": {"case": "mde", "actions": {"Mde_case": {"type": "Compose", "inputs": 1}}},
				"Mdo": {"case": "mdo", "actions": {"Mdo_case": {"type": "Compose", "inputs": 2}}}},
			"default": {"actions": {"Fallback": {"type": "Compose", "inputs": 3}}}},
		"Read": ` + statuses([]string{"Mde_case", "Mdo_case", "Fallback"}, []string{"Route"}) + `}`
	for kind, want := range map[string]string{
		"mdo": `{"Mde_case": "Skipped", "Mdo_case": "Succeeded", "Fallback": "Skipped"}`,
		"x":   `{"Mde_case": "Skipped", "Mdo_case": "Skipped", "Fallback": "Succeeded"}`,
	} {
		result := mustRun(t, actions, SimulateOptions{Trigger: decoded(t, `{"kind": "`+kind+`"}`)})
		same(t, outputsOf(t, result, "Read"), want)
	}
}

func TestEverythingInsideAnActionSkippedByItsRunAfterIsSkipped(t *testing.T) {
	result := mustRun(t, `{
		"Call": {"type": "Http"},
		"Try": {"type": "Scope", "runAfter": {"Call": ["Failed"]},
			"actions": {"In_scope": {"type": "Compose", "inputs": 1}}},
		"Each": {"type": "Foreach", "foreach": "@createArray(1)", "runAfter": {"Call": ["Failed"]},
			"actions": {"In_loop": {"type": "Compose", "inputs": "@item()"}}},
		"Read": `+statuses([]string{"Try", "In_scope", "Each", "In_loop"}, []string{"Try", "Each"})+`}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Call": `[{}]`})})
	same(t, outputsOf(t, result, "Read"), `{"Try": "Skipped", "In_scope": "Skipped", "Each": "Skipped", "In_loop": "Skipped"}`)
}

func TestActionsNestedInABranchNotTakenAreSkippedAtEveryDepth(t *testing.T) {
	nested := []string{"Outer", "Loop", "Inner_if", "Then_action", "Else_action", "Inner_switch", "Case_action", "Default_action"}
	result := mustRun(t, `{
		"Decide": {"type": "If", "expression": "@false",
			"actions": {"Outer": {"type": "Scope", "actions": {
				"Loop": {"type": "Until", "expression": "@true", "limit": {"count": 1}, "actions": {
					"Inner_if": {"type": "If", "expression": "@true",
						"actions": {"Then_action": {"type": "Compose", "inputs": 3}},
						"else": {"actions": {"Else_action": {"type": "Compose", "inputs": 4}}}},
					"Inner_switch": {"type": "Switch", "expression": "x",
						"cases": {"One": {"case": "x", "actions": {"Case_action": {"type": "Compose", "inputs": 1}}}},
						"default": {"actions": {"Default_action": {"type": "Compose", "inputs": 2}}}}}}}}}},
		"Read": `+statuses(nested, []string{"Decide"})+`}`, SimulateOptions{})
	want := []string{}
	for _, name := range nested {
		want = append(want, `"`+name+`": "Skipped"`)
	}
	same(t, outputsOf(t, result, "Read"), "{"+strings.Join(want, ", ")+"}")
}

func TestSkippingNeverReplacesAResultAnActionAlreadyHas(t *testing.T) {
	// The second pass takes the other branch; Yes keeps what it gave in the first.
	result := mustRun(t, `{
		"Each": {"type": "Foreach", "foreach": "@createArray(true, false)", "actions": {
			"Decide": {"type": "If", "expression": "@item()",
				"actions": {"Yes": {"type": "Compose", "inputs": 1}},
				"else": {"actions": {"No": {"type": "Compose", "inputs": 2}}}}}},
		"Read": `+statuses([]string{"Yes", "No"}, []string{"Each"})+`}`, SimulateOptions{})
	same(t, outputsOf(t, result, "Read"), `{"Yes": "Succeeded", "No": "Succeeded"}`)
}

// Variables -----------------------------------------------------------------------------------

func TestVariablesAreInitialisedWrittenAndRead(t *testing.T) {
	result := mustRun(t, `{
		"Init": {"type": "InitializeVariable", "inputs": {"variables": [
			{"name": "rows", "type": "array"},
			{"name": "text", "type": "String", "value": "a"},
			{"name": "count", "type": "integer"}]}},
		"Each": {"type": "Foreach", "foreach": "@createArray('x', 'y')", "runAfter": {"Init": ["Succeeded"]},
			"actions": {
				"Append": {"type": "AppendToArrayVariable", "inputs": {"name": "rows", "value": "@item()"}},
				"More": {"type": "AppendToStringVariable", "inputs": {"name": "text", "value": "@item()"}},
				"Up": {"type": "IncrementVariable", "inputs": {"name": "count", "value": 2}},
				"Down": {"type": "DecrementVariable", "inputs": {"name": "count"}}}},
		"Reset": {"type": "SetVariable", "inputs": {"name": "text", "value": "@{variables('text')}!"},
			"runAfter": {"Each": ["Succeeded"]}},
		"Show": {"type": "Compose", "inputs": {
			"rows": "@variables('rows')", "text": "@variables('text')", "count": "@variables('count')"},
			"runAfter": {"Reset": ["Succeeded"]}}}`, SimulateOptions{})
	same(t, outputsOf(t, result, "Show"), `{"rows": ["x", "y"], "text": "axy!", "count": 2}`)
}

func TestVariableWritesTheEngineRefusesAreRefused(t *testing.T) {
	for name, test := range map[string][2]string{
		"set":           {`"type": "SetVariable", "inputs": {"name": "nope", "value": 1}`, "before it is initialised"},
		"increment":     {`"type": "IncrementVariable", "inputs": {"name": "nope"}`, "before it is initialised"},
		"append-array":  {`"type": "AppendToArrayVariable", "inputs": {"name": "text", "value": 1}`, "not an array"},
		"append-string": {`"type": "AppendToStringVariable", "inputs": {"name": "text", "value": 1}`, "appending 1"},
		"step-a-string": {`"type": "IncrementVariable", "inputs": {"name": "text"}`, "stepped by 1"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ran(t, `{
				"Init": {"type": "InitializeVariable", "inputs": {"variables": [{"name": "text", "type": "string"}]}},
				"Write": {`+test[0]+`, "runAfter": {"Init": ["Succeeded"]}}}`, SimulateOptions{})
			fault := refused(t, err, "")
			if !regexp.MustCompile("^Write: .*" + test[1]).MatchString(fault.Error()) {
				t.Errorf("%s", fault)
			}
		})
	}
}

func TestATerminateEndsTheRunWithItsStatus(t *testing.T) {
	result := mustRun(t, `{
		"Stop": {"type": "Terminate", "inputs": {"runStatus": "Cancelled"}},
		"Never": {"type": "Compose", "inputs": 1, "runAfter": {"Stop": ["Succeeded"]}}}`, SimulateOptions{})
	if got := stepsOfRun(result); result.Status != "Cancelled" || !reflect.DeepEqual(got, []string{"Stop Succeeded"}) {
		t.Errorf("%s %v", result.Status, got)
	}
	if result := mustRun(t, `{"Stop": {"type": "terminate"}}`, SimulateOptions{}); result.Status != "Failed" {
		t.Error(result.Status)
	}
}

func TestAMockedTerminateDoesNotEndTheRun(t *testing.T) {
	result := mustRun(t, `{
		"Stop": {"type": "Terminate", "inputs": {"runStatus": "Failed"}},
		"Then": {"type": "Compose", "inputs": 1, "runAfter": {"Stop": ["Succeeded"]}}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Stop": `[{}]`})})
	if result.Status != "Succeeded" || len(result.Steps) != 2 {
		t.Errorf("%s %v", result.Status, stepsOfRun(result))
	}
}

func TestTheDefinitionIsNotChangedByARun(t *testing.T) {
	document := documentOf(t, fixture(t, "handler.json"))
	before := written(t, document.Definition)
	mocks := mocksOf(t, map[string]string{"Read": "[" + fixture(t, "read-result.json") + "]", "Create": "[{}]"})
	kept := written(t, mocks["Read"][0])
	if _, err := Simulate(document, SimulateOptions{Trigger: decoded(t, `{"id": 1}`), Mocks: mocks}); err != nil {
		t.Fatal(err)
	}
	if written(t, document.Definition) != before || written(t, mocks["Read"][0]) != kept {
		t.Error("the run changed what it was given")
	}
}

func TestACatchReadsWhatFailedInItsScopeWithResult(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	result := mustRun(t, `{
		"Try": {"type": "Scope", "actions": {"Call": {"type": "Http"}, "Next": {"type": "Compose", "inputs": 1}}},
		"Catch": {"type": "Query",
			"inputs": {"from": "@result('Try')", "where": "@equals(item()?['status'], 'Failed')"},
			"runAfter": {"Try": ["Failed"]}},
		"Stamp": {"type": "Compose", "inputs": "@{workflow()?['name']} @{utcNow('yyyy')}"}}`,
		SimulateOptions{Mocks: mocksOf(t, map[string]string{"Call": `[{"status": "Failed"}]`}), Now: &now})
	same(t, outputsOf(t, result, "Catch"), `{"body": [{"name": "Call", "status": "Failed", "inputs": null}]}`)
	same(t, outputsOf(t, result, "Stamp"), `"handler 2026"`)
}

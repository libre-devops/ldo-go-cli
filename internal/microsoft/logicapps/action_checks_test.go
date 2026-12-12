package logicapps

import (
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// problemsOf is the problems of actions given as JSON text.
func problemsOf(t testing.TB, actions string) []ActionProblem {
	t.Helper()
	return ActionProblems(objectOf(t, actions))
}

// rulesOf is the rule of each problem of actions given as JSON text.
func rulesOf(t testing.TB, actions string) []string {
	t.Helper()
	rules := []string{}
	for _, problem := range problemsOf(t, actions) {
		rules = append(rules, problem.Rule)
	}
	return rules
}

// orderedActions is the actions of the Python tests' ORDERED workflow: a loop whose body
// reads, filters and branches, every runAfter naming a sibling.
func orderedActions(t testing.TB) yamltext.Ordered {
	t.Helper()
	return documentOf(t, fixture(t, "ordered.json")).Actions()
}

// orderedWith is ORDERED's actions, with the one at where (keys down) run after another.
func orderedWith(t testing.TB, where []string, runAfter string) yamltext.Ordered {
	t.Helper()
	return withRunAfter(orderedActions(t), where, yamltext.Ordered{{Key: runAfter, Value: []any{"Succeeded"}}})
}

func withRunAfter(node yamltext.Ordered, where []string, runAfter yamltext.Ordered) yamltext.Ordered {
	if len(where) == 0 {
		return append(yamltext.Ordered{}, node...).Set("runAfter", runAfter)
	}
	inner, _ := node.Get(where[0])
	return append(yamltext.Ordered{}, node...).Set(where[0], withRunAfter(inner.(yamltext.Ordered), where[1:], runAfter))
}

// runAfter levels -----------------------------------------------------------------------------

func TestALoopWhoseBodyOrdersItsOwnSiblingsPasses(t *testing.T) {
	if found := ActionProblems(orderedActions(t)); len(found) != 0 {
		t.Errorf("%v", found)
	}
}

func TestARunAfterAtAnotherLevelIsAnErrorAtItsEntry(t *testing.T) {
	for name, test := range map[string]struct {
		where    []string
		runAfter string
		message  string
	}{
		"into-a-container": {[]string{"Done"}, "Keep", "Done runs after Each/Keep, which is not at the same level"},
		"out-of-its-own":   {[]string{"Each", "actions", "Keep"}, "Read", "Each/Keep runs after Read, which"},
		"its-child":        {[]string{"Each"}, "Get", "Each runs after Each/Get, which"},
		"its-parent":       {[]string{"Each", "actions", "Get"}, "Each", "Each/Get runs after Each, which"},
		"else-to-then": {[]string{"Each", "actions", "Decide", "else", "actions", "No"}, "Yes",
			"Each/Decide/No runs after Each/Decide/Yes, which"},
		"case-to-case": {[]string{"Each", "actions", "Route", "cases", "b", "actions", "CaseB"}, "CaseA",
			"Each/Route/CaseB runs after Each/Route/CaseA, which"},
		"itself": {[]string{"Read"}, "Read", "Read runs after itself"},
	} {
		t.Run(name, func(t *testing.T) {
			found := ActionProblems(orderedWith(t, test.where, test.runAfter))
			if len(found) != 1 {
				t.Fatalf("%v", found)
			}
			problem := found[0]
			if problem.Severity != "error" || problem.Rule != "runafter-not-sibling" || !strings.HasPrefix(problem.Message, test.message) {
				t.Errorf("%+v", problem)
			}
			if want := stepsOf(test.where, "runAfter", test.runAfter); !reflect.DeepEqual(problem.Path, want) || !problem.Key {
				t.Errorf("%v %v, want %v", problem.Path, problem.Key, want)
			}
		})
	}
}

func TestARunAfterNamingNothingDeclaredIsLeftToAReferenceCheck(t *testing.T) {
	if found := ActionProblems(orderedWith(t, []string{"Done"}, "Nowhere")); len(found) != 0 {
		t.Errorf("%v", found)
	}
}

// Action shapes -------------------------------------------------------------------------------

func TestWellFormedControlAndDataActionsPass(t *testing.T) {
	found := problemsOf(t, `{
		"Keep": {"type": "Query", "inputs": {"from": "@body('x')", "where": "@true"}},
		"Pick": {"type": "Select", "inputs": {"from": "@body('x')", "select": "@item()"}},
		"Wait": {"type": "Until", "expression": "@true", "limit": {"count": 5, "timeout": "PT1H"}, "actions": {}}}`)
	if len(found) != 0 {
		t.Errorf("%v", found)
	}
}

func TestASelectPastedInAsAQueryFailsOnBothCountsAtItsName(t *testing.T) {
	found := problemsOf(t, `{"Pick": {"type": "Query", "inputs": {"from": "@body('x')", "select": "@item()"}}}`)
	if len(found) != 1 {
		t.Fatalf("%v", found)
	}
	want := ActionProblem{
		"error", "action-shape",
		"Pick (Query) has no inputs.where, which its type needs; it carries inputs.select, which a Query does not take: is this meant to be a Select?",
		value.Path{"Pick"}, true,
	}
	if !reflect.DeepEqual(found[0], want) {
		t.Errorf("%+v", found[0])
	}
}

func TestAnActionMissingWhatItsTypeNeedsIsAnError(t *testing.T) {
	for name, test := range map[string][2]string{
		"until-limit": {`{"type": "Until", "expression": "@true", "limit": {"count": 5}}`, "limit.timeout"},
		"foreach":     {`{"type": "Foreach", "actions": {}}`, "foreach"},
		"if":          {`{"type": "If", "actions": {}}`, "expression"},
		"switch":      {`{"type": "switch", "cases": {}}`, "expression"}, // the type's case does not matter
		"select":      {`{"type": "Select", "inputs": {"select": "@item()"}}`, "inputs.from"},
		"until-all":   {`{"type": "UNTIL"}`, "expression, limit.count, limit.timeout"},
	} {
		t.Run(name, func(t *testing.T) {
			found := problemsOf(t, `{"Broken": `+test[0]+`}`)
			if len(found) != 1 || found[0].Rule != "action-shape" || !strings.Contains(found[0].Message, "has no "+test[1]+",") {
				t.Errorf("%v", found)
			}
		})
	}
}

func TestTemplatedInputsAreNotJudged(t *testing.T) {
	document := documentOf(t, `{"triggers": {}, "actions": {"Keep": {"type": "Query", "inputs": ${jsonencode(x)}}}}`)
	if found := ActionProblems(document.Actions()); len(found) != 0 {
		t.Errorf("%v", found)
	}
}

// Variable writes under a parallel Foreach ------------------------------------------------------

// loopOf is a Foreach holding the actions given, with any settings (more JSON members).
func loopOf(actions, settings string) string {
	if settings != "" {
		settings = ", " + settings
	}
	return `{"type": "Foreach", "foreach": "@body('x')", "actions": ` + actions + settings + `}`
}

const (
	sequentialLoop = `"runtimeConfiguration": {"concurrency": {"repetitions": 1}}`
	appendRows     = `{"type": "AppendToArrayVariable", "inputs": {"name": "rows", "value": "@body('x')"}}`
)

func TestAnAppendInASequentialLoopInsideAParallelOneNamesTheOuterLoop(t *testing.T) {
	inner := loopOf(`{"Append": `+appendRows+`}`, sequentialLoop)
	found := problemsOf(t, `{"Outer": `+loopOf(`{"Inner": `+inner+`}`, `"runtimeConfiguration": {"concurrency": {"repetitions": 4}}`)+`}`)
	if len(found) != 1 {
		t.Fatalf("%v", found)
	}
	problem := found[0]
	want := "Outer/Inner/Append writes variable 'rows' inside Outer, a Foreach that runs in parallel, so a write can be lost: " +
		"set runtimeConfiguration.concurrency.repetitions to 1 on every loop on the way down"
	if problem.Severity != "warning" || problem.Rule != "variable-write-in-parallel-loop" || problem.Message != want || !problem.Key {
		t.Errorf("%+v", problem)
	}
	if !reflect.DeepEqual(problem.Path, value.Path{"Outer", "actions", "Inner", "actions", "Append"}) {
		t.Errorf("%v", problem.Path)
	}
}

func TestALoopWithNoConcurrencySettingRunsInParallel(t *testing.T) {
	rules := rulesOf(t, `{"Each": `+loopOf(`{"Count": {"type": "IncrementVariable", "inputs": {"name": "n"}}}`, "")+`}`)
	if !reflect.DeepEqual(rules, []string{"variable-write-in-parallel-loop"}) {
		t.Errorf("%v", rules)
	}
}

func TestBothParallelLoopsAreNamed(t *testing.T) {
	found := problemsOf(t, `{"Outer": `+loopOf(`{"Inner": `+loopOf(`{"Append": `+appendRows+`}`, "")+`}`, "")+`}`)
	if len(found) != 1 || !strings.Contains(found[0].Message, "inside Outer, Outer/Inner, Foreach loops that run in parallel") {
		t.Errorf("%v", found)
	}
}

func TestASequentialLoopAllTheWayDownPasses(t *testing.T) {
	for name, settings := range map[string]string{
		"one-at-a-time": sequentialLoop,
		"sequential":    `"operationOptions": "Sequential"`,
		"among-others":  `"operationOptions": "DisableAsyncPattern, sequential "`,
		"one-point-oh":  `"runtimeConfiguration": {"concurrency": {"repetitions": 1.0}}`,
	} {
		t.Run(name, func(t *testing.T) {
			inner := loopOf(`{"Append": `+appendRows+`}`, settings)
			if found := problemsOf(t, `{"Outer": `+loopOf(`{"Inner": `+inner+`}`, settings)+`}`); len(found) != 0 {
				t.Errorf("%v", found)
			}
		})
	}
}

func TestAWriteOutsideAnyLoopPasses(t *testing.T) {
	if found := problemsOf(t, `{"Append": `+appendRows+`}`); len(found) != 0 {
		t.Errorf("%v", found)
	}
}

func TestATemplatedConcurrencyIsNotJudged(t *testing.T) {
	for _, settings := range []string{
		`"runtimeConfiguration": {"concurrency": {"repetitions": "TFTPL_TOKEN"}}`,
		`"runtimeConfiguration": {"concurrency": "TFTPL_TOKEN"}`,
		`"runtimeConfiguration": "TFTPL_TOKEN"`,
	} {
		if found := problemsOf(t, `{"Each": `+loopOf(`{"Append": `+appendRows+`}`, settings)+`}`); len(found) != 0 {
			t.Errorf("%s: %v", settings, found)
		}
	}
}

func TestAWriteWithNoNameIsStillAWrite(t *testing.T) {
	found := problemsOf(t, `{"Each": `+loopOf(`{"Set": {"type": "SetVariable"}}`, "")+`}`)
	if len(found) != 1 || !strings.HasPrefix(found[0].Message, "Each/Set writes variable '?' inside Each, a Foreach") {
		t.Errorf("%v", found)
	}
}

// item() outside an iteration -----------------------------------------------------------------

func TestItemIsBoundInALoopAndInAFilterOrSelect(t *testing.T) {
	found := problemsOf(t, `{
		"Keep": {"type": "Query", "inputs": {"from": "@body('x')", "where": "@equals(item(), 1)"}},
		"Pick": {"type": "Select", "inputs": {"from": "@body('x')", "select": {"a": "@item()"}}},
		"Each": `+loopOf(`{
			"Use": {"type": "Compose", "inputs": "@{item()?['name']}"},
			"Named": {"type": "Compose", "inputs": "@items('Each')"}}`, "")+`}`)
	if len(found) != 0 {
		t.Errorf("%v", found)
	}
}

func TestItemInAComposeOutsideAnyLoopIsAnErrorAtItsValue(t *testing.T) {
	found := problemsOf(t, `{"Route": {"type": "Compose", "inputs": {"handler": "@toLower(item()?['handler'])"}}}`)
	want := ActionProblem{
		"error", "item-outside-iteration",
		"Route uses item() outside a Foreach, a Filter array's where or a Select's select, where it is null when the workflow runs",
		value.Path{"Route", "inputs", "handler"}, false,
	}
	if len(found) != 1 || !reflect.DeepEqual(found[0], want) {
		t.Errorf("%+v", found)
	}
}

func TestItemInAFiltersFromIsNotBoundByTheFilter(t *testing.T) {
	rules := rulesOf(t, `{"Keep": {"type": "Query", "inputs": {"from": "@item()", "where": "@true"}}}`)
	if !reflect.DeepEqual(rules, []string{"item-outside-iteration"}) {
		t.Errorf("%v", rules)
	}
}

func TestALoopsOwnForeachIsEvaluatedOutsideIt(t *testing.T) {
	rules := rulesOf(t, `{"Each": {"type": "Foreach", "foreach": "@item()", "actions": {}}}`)
	if !reflect.DeepEqual(rules, []string{"item-outside-iteration"}) {
		t.Errorf("%v", rules)
	}
}

func TestItemsMustNameAForeachAroundTheAction(t *testing.T) {
	found := problemsOf(t, `{
		"Each": `+loopOf(`{}`, "")+`,
		"After": {"type": "Compose", "inputs": ["@{items('Each')}", "@items('Each')"]}}`)
	want := ActionProblem{ // the same problem twice is reported once, at the first
		"error", "item-outside-iteration", "After uses items('Each'), but no Foreach of that name encloses it",
		value.Path{"After", "inputs", 0}, false,
	}
	if len(found) != 1 || !reflect.DeepEqual(found[0], want) {
		t.Errorf("%+v", found)
	}
	other := problemsOf(t, `{"After": {"type": "Compose", "inputs": "@concat(items(12), items(null), items(1.5), items(true), items(), items(item()))"}}`)
	var said []string
	for _, problem := range other {
		said = append(said, strings.TrimSuffix(strings.TrimPrefix(problem.Message, "After uses "), ", but no Foreach of that name encloses it"))
	}
	if want := "items(12);items(None);items(1.5);items(True);" +
		"item() outside a Foreach, a Filter array's where or a Select's select, where it is null when the workflow runs"; strings.Join(said, ";") != want {
		t.Errorf("%v", said)
	}
}

func TestTextThatOnlyLooksLikeItemIsNotAnExpression(t *testing.T) {
	found := problemsOf(t, `{
		"Note": {"type": "Compose", "inputs": "each item() is read"},
		"Quoted": {"type": "Compose", "inputs": "@concat('item()', '')"},
		"Escaped": {"type": "Compose", "inputs": "@@item()"},
		"Unparsed": {"type": "Compose", "inputs": "@item(("},
		"Unclosed": {"type": "Compose", "inputs": "x @{item("},
		"Noted": {"type": "Compose", "inputs": "x", "description": "@{item()}"},
		"Templated": {"type": "Compose", "inputs": "@items('TFTPL_TOKEN')"}}`)
	if len(found) != 0 {
		t.Errorf("%v", found)
	}
}

func TestProblemsComeInRuleOrder(t *testing.T) {
	rules := rulesOf(t, `{
		"Each": {"type": "Foreach", "foreach": "@item()", "runAfter": {"Each": ["Succeeded"]},
			"actions": {"Set": {"type": "SetVariable", "inputs": {"name": 5, "value": "@items('Nope')"}}}},
		"Keep": {"type": 7}, "Pick": {"type": "Query", "inputs": "TFTPL_TOKEN"}}`)
	want := []string{"runafter-not-sibling", "variable-write-in-parallel-loop", "item-outside-iteration", "item-outside-iteration"}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("%v", rules)
	}
}

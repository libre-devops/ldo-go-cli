package logicapps

import (
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

const triggerText = `{"title": "Phish", "count": 2, "hosts": ["web01", "web02"], "owner": null}`

// evaluated is what text gives against the trigger the Python's tests use.
func evaluated(t testing.TB, text string) (any, error) {
	t.Helper()
	return NewEvaluator(State{Trigger: decoded(t, triggerText)}).Value(text)
}

func TestAnEvaluationErrorIsAnInputErrorNamingItsAction(t *testing.T) {
	fault := evaluationError("length() of null").in("Each/Count")
	if !errs.Is(fault, errs.Input) || fault.Error() != "Each/Count: length() of null" || fault.Action != "Each/Count" {
		t.Errorf("%v %q", fault, fault.Action)
	}
	unnamed := evaluationError("length() of null").hinted("mind the null").in("")
	if unnamed.Error() != "length() of null" || !unnamed.located || unnamed.Hint() != "mind the null" || errs.HintOf(unnamed) != "mind the null" {
		t.Errorf("%v", unnamed)
	}
}

func TestAnExpressionThatCannotBeReadSaysWhere(t *testing.T) {
	for name, test := range map[string][2]string{
		"whole":         {"@concat('a', )", "cannot read @concat('a', ): a value is needed, not \")\" (character 14)"},
		"never-closed":  {"x @{a(", "cannot read x @{a(: its @{ is never closed with } (character 3)"},
		"second-of-two": {"@{a()} @{b(}", "cannot read @{b(}: it ends where a value is needed (character 5)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := evaluated(t, test[0])
			if fault := refused(t, err, ""); fault.Error() != test[1] {
				t.Errorf("%s", fault)
			}
		})
	}
}

func TestAFunctionTheLanguageDoesNotHaveNamesTheOneMeant(t *testing.T) {
	_, err := evaluated(t, "@concatt('a')")
	want := "concatt() is not a function the workflow definition language has: did you mean concat()?"
	if fault := refused(t, err, ""); fault.Error() != want {
		t.Errorf("%s", fault)
	}
}

// Evaluating --------------------------------------------------------------------------------

func TestAWholeValueExpressionKeepsItsTypeAndInterpolationGivesText(t *testing.T) {
	for text, want := range map[string]string{
		"@triggerBody()?['count']":                       `2`,
		"@{triggerBody()?['count']}":                     `"2"`,
		"Hosts: @{join(triggerBody()?['hosts'], ', ')}!": `"Hosts: web01, web02!"`,
		"@@{not an expression}":                          `"@{not an expression}"`,
	} {
		got, err := evaluated(t, text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		same(t, got, want)
	}
	got, err := NewEvaluator(State{}).Value(decoded(t, `{"a": ["@add(1, 2)", 3]}`))
	if err != nil {
		t.Fatal(err)
	}
	same(t, got, `{"a": [3, 3]}`)
}

func TestTextIsWrittenAsInterpolationWritesIt(t *testing.T) {
	for text, want := range map[string]string{
		`null`: "", `true`: "true", `false`: "false", `1.5`: "1.5", `{"a": 1}`: `{"a": 1}`, `[1]`: "[1]",
		`"text"`: "text", `12`: "12", `1.0`: "1.0", `1e400`: "inf", `[1e400, "\u00e9"]`: `[Infinity, "\u00e9"]`,
	} {
		if got := AsText(decoded(t, text)); got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}

func TestFunctionsGiveWhatTheEngineGives(t *testing.T) {
	for text, want := range map[string]string{
		"@concat('a', null, 'b')":                                 `"ab"`, // null is empty: if() evaluates both branches
		"@coalesce(null, triggerBody()?['owner'], 'nobody')":      `"nobody"`,
		"@if(greater(triggerBody()?['count'], 1), 'many', 'one')": `"many"`,
		"@and(true, not(false), or(false, true))":                 `true`,
		"@equals(length(triggerBody()?['hosts']), 2)":             `true`,
		"@greaterOrEquals(2, 2)":                                  `true`,
		"@lessOrEquals(3, 2)":                                     `false`,
		"@less(1, 2)":                                             `true`,
		"@empty('')":                                              `true`,
		"@empty(null)":                                            `true`,
		"@first(triggerBody()?['hosts'])":                         `"web01"`,
		"@last('abc')":                                            `"c"`,
		"@first(createArray())":                                   `null`,
		"@take(skip(createArray(1, 2, 3), 1), 1)":                 `[2]`,
		"@split('a,b', ',')":                                      `["a", "b"]`,
		"@TOLOWER('ABC')":                                         `"abc"`, // function names are not case sensitive
		"@toUpper(trim(' a '))":                                   `"A"`,
		"@startsWith('incident', 'inc')":                          `true`,
		"@endsWith('incident', 'dent')":                           `true`,
		"@indexOf('incident', 'c')":                               `2`,
		"@substring('incident', 2, 3)":                            `"cid"`,
		"@substring('incident', 2)":                               `"cident"`,
		"@replace('a-b', '-', '_')":                               `"a_b"`,
		"@contains('phishing', 'phish')":                          `true`,
		`@contains(json('{"a": 1}'), 'a')`:                        `true`,
		"@union(createArray(1, 2), createArray(2, 3))":            `[1, 2, 3]`,
		"@int('7')":                                               `7`,
		"@float('1.5')":                                           `1.5`,
		"@sub(mul(3, 4), 2)":                                      `10`,
		"@string(true)":                                           `"true"`,
		"@decodeUriComponent('a%20b')":                            `"a b"`,
		"@encodeUriComponent('a b/c')":                            `"a%20b%2Fc"`,
		"@triggerOutputs()['body']['title']":                      `"Phish"`,
		"@triggerBody().title":                                    `"Phish"`,
		"@triggerBody()?.missing":                                 `null`,
		"@triggerBody()?['hosts']?[5]":                            `null`,
		"@json('[1]')":                                            `[1]`,
		"@json(createArray(1))":                                   `[1]`,
	} {
		t.Run(text, func(t *testing.T) {
			got, err := evaluated(t, text)
			if err != nil {
				t.Fatal(err)
			}
			same(t, got, want)
		})
	}
}

// failing runs each text, which must be refused with a message the pattern matches: the
// patterns are the Python tests' own.
func failing(t *testing.T, cases map[string]string) {
	t.Helper()
	for text, pattern := range cases {
		t.Run(text, func(t *testing.T) {
			_, err := evaluated(t, text)
			if fault := refused(t, err, ""); !regexp.MustCompile(pattern).MatchString(fault.Error()) {
				t.Errorf("%q does not match %s", fault, pattern)
			}
		})
	}
}

func TestWhatFailsARunFailsHere(t *testing.T) {
	failing(t, map[string]string{
		"@concat('n=', 1)":                            `concat\(\) given 1: wrap it in string\(\)`,
		"@length(triggerBody()?['owner'])":            `length\(\) of null`,
		"@join(triggerBody()?['title'], ',')":         `join\(\) of 'Phish'`,
		"@replace(triggerBody()?['owner'], 'a', 'b')": `replace\(\) of None`,
		"@toLower(null)":                              `toLower\(\) of None`,
		"@if('yes', 1, 2)":                            `if\(\) of 'yes': it takes true or false`,
		"@if(true, 1, length(null))":                  `length\(\) of null`, // both branches evaluated
		"@and(true, 1)":                               `and\(\) of 1`,
		"@first(null)":                                `first\(\) of None`,
		"@contains(1, 1)":                             `contains\(\) on 1`,
		"@substring('abc', 2, 5)":                     `substring\(\) past the end`,
		"@triggerBody()?['owner']['name']":            "index 'name' into null",
		"@triggerBody()['missing']":                   "no property 'missing'",
		"@triggerBody()?['hosts'][5]":                 "cannot index an array of 2 with 5",
		"@int('seven')":                               `int\(\) cannot take \['seven'\]`,
		"@ticks('2026-01-31')":                        `function not modelled: ticks\(\)`,
	})
}

func TestTheRunStateFunctionsReadWhatHasRun(t *testing.T) {
	evaluator := NewEvaluator(State{
		Parameters: objectOf(t, `{"prefix": "SIR"}`),
		Results: objectOf(t, `{
			"Read": {"status": "Succeeded", "outputs": {"statusCode": 200, "body": {"a": 1}}},
			"Compose": {"status": "Succeeded", "outputs": "text"},
			"Skipped": {"status": "Skipped"}}`),
		Variables:  objectOf(t, `{"rows": [1]}`),
		Items:      []LoopItem{{"Each", "outer"}, {nil, "inner"}},
		Iterations: map[string]int{"Poll": 2},
	})
	for text, want := range map[string]string{
		"@parameters('prefix')":                    `"SIR"`,
		"@body('Read')":                            `{"a": 1}`,
		"@outputs('Read')['statusCode']":           `200`,
		"@body('Compose')":                         `"text"`,
		"@actions('Skipped')?['outputs']?['body']": `null`,
		"@variables('rows')":                       `[1]`,
		"@item()":                                  `"inner"`,
		"@items('Each')":                           `"outer"`,
		"@iterationIndexes('Poll')":                `2`,
	} {
		got, err := evaluator.Value(text)
		if err != nil {
			t.Errorf("%s: %v", text, err)
			continue
		}
		same(t, got, want)
	}
}

func TestTheRunStateFunctionsRefuseWhatIsNotThere(t *testing.T) {
	for text, pattern := range map[string]string{
		"@triggerBody()":            "no trigger body was given",
		"@parameters('nope')":       `parameters\('nope'\) has no value here`,
		"@variables('nope')":        "before it is initialised",
		"@item()":                   `item\(\) outside a Foreach`,
		"@items('Each')":            "outside that Foreach",
		"@iterationIndexes('Poll')": "outside that Until",
		"@body('Later')":            "'Later', which has not run",
		"@body('Skipped')":          `an action that gave none \(Skipped\)`,
	} {
		t.Run(text, func(t *testing.T) {
			evaluator := NewEvaluator(State{Results: objectOf(t, `{"Skipped": {"status": "Skipped"}}`)})
			_, err := evaluator.Value(text)
			fault := refused(t, err, "")
			if !regexp.MustCompile(pattern).MatchString(fault.Error()) {
				t.Errorf("%q does not match %s", fault, pattern)
			}
			if text == "@body('Skipped')" && fault.Hint() != "actions('X')?['outputs'] is null-safe where outputs('X') is not" {
				t.Errorf("hint %q", fault.Hint())
			}
		})
	}
}

// Conditions --------------------------------------------------------------------------------

func TestAConditionIsAnExpressionOrTheDesignersObjectForm(t *testing.T) {
	evaluator := NewEvaluator(State{Trigger: decoded(t, triggerText)})
	if met, err := evaluator.Condition("@equals(triggerBody()?['count'], 2)"); err != nil || !met {
		t.Errorf("%v %v", met, err)
	}
	designer := decoded(t, `{"and": [
		{"equals": ["@triggerBody()?['title']", "Phish"]},
		{"not": {"contains": ["@triggerBody()?['hosts']", "web03"]}},
		{"or": [{"greater": ["@triggerBody()?['count']", 5]}, {"startsWith": ["ab", "a"]}]}]}`)
	if met, err := evaluator.Condition(designer); err != nil || !met {
		t.Errorf("%v %v", met, err)
	}
}

func TestAConditionMustComeOutTrueOrFalse(t *testing.T) {
	evaluator := NewEvaluator(State{Trigger: decoded(t, triggerText)})
	_, err := evaluator.Condition("@triggerBody()?['title']")
	if fault := refused(t, err, "not true or false"); fault.Error() != "a condition gave 'Phish', not true or false" {
		t.Errorf("%s", fault)
	}
	_, err = evaluator.Condition(decoded(t, `{"equals": [1, 1], "less": [1, 2]}`))
	if fault := refused(t, err, "one operator"); fault.Error() != "a condition object has one operator, not ['equals', 'less']" {
		t.Errorf("%s", fault)
	}
}

// Lists, objects and dates ------------------------------------------------------------------

func TestListObjectAndDateFunctions(t *testing.T) {
	for text, want := range map[string]string{
		"@min(3, 1, 2)":                                             `1`,
		"@max(createArray(3, 1, 2))":                                `3`,
		"@sort(createArray(3, 1, 2))":                               `[1, 2, 3]`,
		`@sort(json('[{"n": 2}, {"n": 1}]'), 'n')`:                  `[{"n": 1}, {"n": 2}]`,
		"@reverse(createArray(1, 2))":                               `[2, 1]`,
		"@intersection(createArray(1, 2, 3), createArray(2, 3, 4))": `[2, 3]`,
		"@range(2, 3)":                                              `[2, 3, 4]`,
		"@lastIndexOf('a.b.c', '.')":                                `3`,
		`@addProperty(json('{"a": 1}'), 'b', 2)`:                    `{"a": 1, "b": 2}`,
		`@setProperty(json('{"a": 1}'), 'a', 2)`:                    `{"a": 2}`,
		`@removeProperty(json('{"a": 1, "b": 2}'), 'a')`:            `{"b": 2}`,
		"@formatDateTime('2026-01-31T09:05:07Z', 'yyyy-MM-dd')":     `"2026-01-31"`,
		"@formatDateTime('2026-01-31T09:05:07Z')":                   `"2026-01-31T09:05:07.0000000Z"`,
		"@addToTime('2026-01-31T09:00:00Z', 1, 'Month', 's')":       `"2026-02-28T09:00:00"`,
		"@subtractFromTime('2026-01-31T09:00:00Z', 2, 'Hour', 's')": `"2026-01-31T07:00:00"`,
		"@addDays('2026-01-31T09:00:00Z', -1, 'yyyy-MM-dd')":        `"2026-01-30"`,
		"@addMinutes('2026-01-31T09:00:00Z', 90, 'HH:mm')":          `"10:30"`,
		"@addHours('2026-01-31T09:00:00Z', 1, 'HH')":                `"10"`,
		"@addSeconds('2026-01-31T09:00:00Z', 5, 'ss')":              `"05"`,
		"@startOfMonth('2026-01-31T09:00:00Z', 'yyyy-MM-dd')":       `"2026-01-01"`,
		"@startOfDay('2026-01-31T09:00:00Z', 's')":                  `"2026-01-31T00:00:00"`,
		"@startOfHour('2026-01-31T09:30:00Z', 's')":                 `"2026-01-31T09:00:00"`,
		"@dayOfMonth('2026-01-31T09:00:00Z')":                       `31`,
		"@dayOfWeek('2026-02-01T09:00:00Z')":                        `0`, // a Sunday, as .NET counts
		"@dayOfYear('2026-02-01T09:00:00Z')":                        `32`,
	} {
		t.Run(text, func(t *testing.T) {
			got, err := evaluated(t, text)
			if err != nil {
				t.Fatal(err)
			}
			same(t, got, want)
		})
	}
}

func TestListObjectAndDateFunctionsRefuseWhatTheEngineRefuses(t *testing.T) {
	failing(t, map[string]string{
		"@min(createArray())":                                    `min\(\) of nothing`,
		"@sort('abc')":                                           `sort\(\) of 'abc'`,
		`@addProperty(json('{"a": 1}'), 'a', 2)`:                 "'a' is already there",
		"@setProperty(null, 'a', 1)":                             `setProperty\(\) of None`,
		"@removeProperty('x', 'a')":                              `removeProperty\(\) of 'x'`,
		"@subtractFromTime('2026-01-31T09:00:00Z', '2', 'Hour')": "takes a whole number",
		"@formatDateTime('31/01/2026')":                          `formatDateTime\(\) cannot take .*not an ISO 8601`,
		"@addDays(null, 1)":                                      `addDays\(\) cannot take .*a timestamp is text`,
	})
}

func TestUTCNowIsTheTimeGivenAndNeverTheClock(t *testing.T) {
	now := time.Date(2026, 1, 31, 9, 0, 0, 0, time.UTC)
	pinned := NewEvaluator(State{Now: &now})
	if got, err := pinned.Value("@utcNow()"); err != nil || got != "2026-01-31T09:00:00.0000000Z" {
		t.Errorf("%v %v", got, err)
	}
	if got, err := pinned.Value("@utcNow('yyyy')"); err != nil || got != "2026" {
		t.Errorf("%v %v", got, err)
	}
	_, err := NewEvaluator(State{}).Value("@utcNow()")
	if fault := refused(t, err, "no time was given"); fault.Hint() != "give the run a time to use as now" {
		t.Errorf("hint %q", fault.Hint())
	}
}

func TestGuidsCountUpFromOneInAnyFormat(t *testing.T) {
	evaluator := NewEvaluator(State{})
	for _, test := range [][2]string{
		{"@guid()", "00000000-0000-0000-0000-000000000001"},
		{"@guid('N')", "00000000000000000000000000000002"},
		{"@guid('b')", "{00000000-0000-0000-0000-000000000003}"},
		{"@guid('P')", "(00000000-0000-0000-0000-000000000004)"},
	} {
		if got, err := evaluator.Value(test[0]); err != nil || got != test[1] {
			t.Errorf("%s: %v %v", test[0], got, err)
		}
	}
	_, err := evaluator.Value("@guid('X')")
	refused(t, err, "guid() format is N, D, B or P, not 'X'")
}

func TestWorkflowGivesTheWorkflowsNameAndAStandInRun(t *testing.T) {
	evaluator := NewEvaluator(State{WorkflowName: "router"})
	if got, _ := evaluator.Value("@workflow()?['name']"); got != "router" {
		t.Errorf("%v", got)
	}
	if got, _ := evaluator.Value("@workflow()['run']['name']"); got != "offline" {
		t.Errorf("%v", got)
	}
}

func TestResultListsWhatAContainerHoldsThatHasRun(t *testing.T) {
	evaluator := NewEvaluator(State{
		Results: objectOf(t, `{"Call": {"status": "Failed"}}`),
		Scopes:  map[string][]string{"Try": {"Call", "Never"}},
	})
	got, err := evaluator.Value("@result('Try')")
	if err != nil {
		t.Fatal(err)
	}
	same(t, got, `[{"status": "Failed"}]`)
	_, err = evaluator.Value("@result('Call')")
	refused(t, err, "holds none, or not yet run")
}

func TestAnUnrenderedTemplateTokenIsAValue(t *testing.T) {
	got, err := evaluated(t, "@concat('v', TFTPL_TOKEN)")
	if err != nil || got != "vTFTPL_TOKEN" {
		t.Errorf("%v %v", got, err)
	}
}

// The evaluator's other doors: a tree already read, and a function called by name.
func TestAnExpressionAlreadyReadAndAFunctionCalledByName(t *testing.T) {
	evaluator := NewEvaluator(State{})
	node, err := ParseExpression("add(1, 2.5)")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := evaluator.Evaluate(node); err != nil || got != json.Number("3.5") { // a float, in Python's spelling
		t.Errorf("%v %v", got, err)
	}
	got, err := evaluator.Call("UNION", []any{decoded(t, `[1, 2]`), decoded(t, `[2, 3]`)})
	if err != nil {
		t.Fatal(err)
	}
	same(t, got, `[1, 2, 3]`)
	if _, err := evaluator.Call("add", []any{1}); err == nil || err.Error() != "add() cannot take [1]: <lambda>() missing 1 required positional argument: 'right'" {
		t.Errorf("%v", err)
	}
	if _, err := evaluator.Evaluate(nil); err == nil {
		t.Error("nothing is not an expression")
	}
	if got, err := evaluator.Value(yamltext.Ordered{{Key: "a", Value: 1}}); err != nil || written(t, got) != `{"a": 1}` {
		t.Errorf("%v %v", got, err)
	}
}

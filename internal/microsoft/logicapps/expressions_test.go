package logicapps

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The shared cases are the Python package's and the PowerShell twin's too.
func TestEachSharedExpressionCase(t *testing.T) {
	cases := sharedcases.Cases(t, "wdl-expressions")
	if len(cases) != 33 {
		t.Fatalf("%d shared cases, not the 33 the Python runs", len(cases))
	}
	for _, found := range cases {
		t.Run(sharedcases.Name(found), func(t *testing.T) {
			text := sharedcases.Text(found, "value")
			got := [][]any{}
			for _, problem := range ExpressionProblems(text) {
				got = append(got, []any{problem.Severity, problem.Rule, problem.Message})
			}
			listed, _ := found.Get("problems")
			want := [][]any{}
			for _, item := range listed.([]any) {
				want = append(want, item.([]any))
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s\ngot  %v\nwant %v", text, got, want)
			}
		})
	}
}

func whole(digits string) Literal { return Literal{json.Number(digits)} }

func TestAnExpressionReadsAsCallsLiteralsAndIndexing(t *testing.T) {
	for _, test := range []struct {
		text string
		want Node
	}{
		{"body('Read')?['value'][0].id", Index{
			Base: Index{
				Base: Index{Base: Call{"body", []Node{Literal{"Read"}}}, Key: Literal{"value"}, Safe: true},
				Key:  whole("0"),
			},
			Key: Literal{"id"},
		}},
		{"if(true, null, 'it''s')", Call{"if", []Node{Literal{true}, Literal{nil}, Literal{"it's"}}}},
		{"add(-1, .5, 2.25)", Call{"add", []Node{whole("-1"), Literal{0.5}, Literal{2.25}}}},
		{" utcNow( ) ", Call{"utcNow", []Node{}}},
	} {
		got, err := ParseExpression(test.text)
		if err != nil || !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s\ngot  %#v %v\nwant %#v", test.text, got, err, test.want)
		}
	}
}

func TestAFaultIsAnInputErrorSayingWhere(t *testing.T) {
	_, err := ParseExpression("concat('a', )")
	fault, ok := err.(*ExpressionError)
	if !ok || !errs.Is(err, errs.Input) {
		t.Fatalf("%T %v", err, err)
	}
	if fault.Reason != `a value is needed, not ")"` || fault.Position != 13 || fault.Error() != fault.Reason {
		t.Errorf("%q at %d", fault.Reason, fault.Position)
	}
}

func TestAValueInParts(t *testing.T) {
	for text, want := range map[string][]Segment{
		"plain":                 {{false, "plain"}},
		"@body('a')":            {{true, "body('a')"}},
		"@@body":                {{false, "@body"}},
		"@{a()} and @{b('}')}!": {{true, "a()"}, {false, " and "}, {true, "b('}')"}, {false, "!"}},
		"x @@{a()} @{b()}":      {{false, "x @{a()} "}, {true, "b()"}},
		"":                      {},
	} {
		got, err := ExpressionSegments(text)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v %v", text, got, err)
		}
	}
	if _, err := ExpressionSegments("x @{a("); err == nil || !strings.Contains(err.Error(), "never closed") {
		t.Errorf("%v", err)
	}
}

func TestCallsAreFoundOutermostFirst(t *testing.T) {
	node, err := ParseExpression("toUpper(body(first(variables('names'))))?[string(1)]")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, call := range CallsIn(node) {
		names = append(names, call.Name)
	}
	if want := []string{"toUpper", "body", "first", "variables", "string"}; !reflect.DeepEqual(names, want) {
		t.Errorf("%v", names)
	}
}

func TestAValueHoldsAnExpressionWhenItStartsWithAtOrInterpolates(t *testing.T) {
	for text, want := range map[string]bool{"@x()": true, "a @{x()}": true, "@@x": false, "soc@example.com": false} {
		if IsExpression(text) != want {
			t.Errorf("%s: %v", text, !want)
		}
	}
}

func TestEveryFunctionOfTheLanguageIsKnown(t *testing.T) {
	for _, name := range Functions {
		t.Run(name, func(t *testing.T) {
			found := ExpressionProblems("@" + name + "()")
			if _, deprecated := Deprecated[name]; deprecated {
				if len(found) != 1 || found[0].Rule != "expression-deprecated" {
					t.Errorf("%v", found)
				}
				return
			}
			if len(found) != 0 {
				t.Errorf("%v", found)
			}
		})
	}
}

func TestTheReferencesFunctionsAreAllThere(t *testing.T) {
	if len(Functions) != 137+2 { // the reference's, and two shorthands
		t.Errorf("%d functions", len(Functions))
	}
	seen := map[string]bool{}
	for _, name := range Functions {
		if seen[name] {
			t.Errorf("%s is there twice", name)
		}
		seen[name] = true
	}
}

// What the Python's tests leave to the shared cases and its own pattern, and a port has to
// get right by hand.
func TestTheReaderReadsWhatThePythonsPatternReads(t *testing.T) {
	for text, want := range map[string]string{
		"'never closed":         `"'" is not part of the language`,
		"'a''b":                 `"'" is not part of the language`,
		"1 2":                   `"2" follows the end of it`,
		"-":                     `"-" is not part of the language`,
		"a(1":                   `it ends where ")" or "," is needed`,
		"a(1 2)":                `")" or "," is needed, not "2"`,
		"a()[1":                 `it ends where "]" is needed`,
		"a().":                  "it ends where a property name is needed",
		"a().1":                 `".1" follows the end of it`,
		"a()?.'x'":              `a property name is needed after "?.", not "'x'"`,
		"concat":                "concat is not a value: a function is called with brackets, concat(...)",
		")":                     `a value is needed, not ")"`,
		"":                      "it is empty",
		" \u00a0\u2003":         "it is empty",
		"a(\u00e9)":             "\"\u00e9\" is not part of the language",
		"a()[TFTPL_TOKEN]]":     `"]" follows the end of it`,
		"\u0661\u0662(":         `"(" follows the end of it`,
		"a(\u0661.\u0665, .5x)": `")" or "," is needed, not "x"`,
	} {
		_, err := ParseExpression(text)
		if err == nil || err.Error() != want {
			t.Errorf("%q: %v, want %s", text, err, want)
		}
	}
	node, err := ParseExpression("a(\u0661\u0662, -\u0663.\u0665, TFTPL_TOKEN, x_TFTPL_TOKEN)")
	want := Call{"a", []Node{whole("12"), Literal{-3.5}, Literal{"TFTPL_TOKEN"}, Literal{"x_TFTPL_TOKEN"}}}
	if err != nil || !reflect.DeepEqual(node, want) {
		t.Errorf("%#v %v", node, err)
	}
}

func TestALongExpressionIsShownAroundItsFault(t *testing.T) {
	long := "@concat(" + strings.Repeat("'a', ", 30) + ")"
	found := ExpressionProblems(long)
	if len(found) != 1 || !strings.HasPrefix(found[0].Message, "cannot read ...") || !strings.HasSuffix(found[0].Message, `a value is needed, not ")" (character 159)`) {
		t.Errorf("%v", found)
	}
	if got := around(strings.Repeat("x", 70), 5); got != strings.Repeat("x", 60)+"..." {
		t.Error(got)
	}
	if got := around(strings.Repeat("x", 70), 200); got != "..." {
		t.Error(got)
	}
}

func TestATemplatesTokenIsNeverReported(t *testing.T) {
	for _, text := range []string{"@{TFTPL_TOKEN(", "@concat(TFTPL_TOKEN", "@TFTPL_TOKEN()", "x @{a(TFTPL_TOKEN"} {
		if found := ExpressionProblems(text); len(found) != 0 {
			t.Errorf("%s: %v", text, found)
		}
	}
	if FunctionProblem("x_TFTPL_TOKEN") != nil || FunctionProblem("concat") != nil {
		t.Error("a function a token names, or one the language has, is no problem")
	}
	if problem := FunctionProblem("zzzzzzzz"); problem == nil || problem.Message != "zzzzzzzz() is not a function the workflow definition language has" {
		t.Errorf("%v", problem)
	}
}

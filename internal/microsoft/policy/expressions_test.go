package policy

import (
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// fakeScope is a scope with fixed parameters and fields.
type fakeScope struct{ parameters object }

func (s fakeScope) Parameter(name string) (any, error) {
	found, _ := s.parameters.Get(name)
	return found, nil
}

func (fakeScope) Field(name string) (any, error) {
	switch name {
	case "name":
		return "stapp", nil
	case "tags":
		return object{{Key: "env", Value: "prd"}}, nil
	}
	return "", nil
}

func (fakeScope) Current(name string, named bool) (any, error) {
	if !named {
		return "current None", nil
	}
	return "current " + name, nil
}

func (fakeScope) Now() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 123456789, time.UTC) }

func (fakeScope) RequestContext() object { return object{{Key: "apiVersion", Value: "2023-01-01"}} }

func (fakeScope) Policy() object { return object{{Key: "assignmentId", Value: "a"}} }

func (fakeScope) ResourceGroup() (object, error) { return object{{Key: "name", Value: "rg-app"}}, nil }

func (fakeScope) Subscription() (object, error) {
	return object{{Key: "subscriptionId", Value: "s"}}, nil
}

func evaluate(text string) (any, error) {
	return EvaluateText("["+text+"]", fakeScope{})
}

func TestParseReadsCallsMembersAndLiterals(t *testing.T) {
	node, err := Parse("concat('it''s', parameters('x').a[0], 1, 2.5, true, null)")
	if err != nil {
		t.Fatal(err)
	}
	called := node.(*Call)
	if called.Arguments[0].(*Literal).Value != "it's" {
		t.Errorf("the quote: %v", called.Arguments[0])
	}
	index := called.Arguments[1].(*Member).Key.(*Literal).Value
	if sharedcases.Shape(index) != sharedcases.Shape(whole(0)) {
		t.Errorf("the index: %v", index)
	}
	if called.Arguments[3].(*Literal).Value != 2.5 || called.Arguments[4].(*Literal).Value != true ||
		called.Arguments[5].(*Literal).Value != nil {
		t.Errorf("the literals: %v", called.Arguments[2:])
	}
}

func TestParseSaysWhereAnExpressionCannotBeRead(t *testing.T) {
	for text, message := range map[string]string{
		"":                "the expression is empty, at character 1 of []",
		"concat('a'":      "the expression ends early, at character 11",
		"concat('a') 'b'": "follows a complete expression",
		"concat(,)":       "',' cannot start a value",
		"concat('a').":    "the expression ends early",
		"a":               "'a' cannot start a value",
		"concat('a').1":   "a property name after '.' was expected, not '1'",
		"concat('a'}":     "'}' cannot be read, at character 11",
		"first('a'[0)":    "']' was expected, not ')'",
		"'it''":           `"'" cannot be read, at character 5`, // a doubled quote nothing closes: its first half closes the text
		"-x":              "'-x' cannot be read",
		"   ":             "the expression is empty",
	} {
		_, err := Parse(text)
		inputError(t, err, message)
		if errs.HintOf(err) == "" {
			t.Errorf("%q: no hint", text)
		}
	}
}

func TestTextThatIsNotAnExpressionIsItself(t *testing.T) {
	for given, want := range map[any]any{"[[not an expression]": "[not an expression]", "plain": "plain", 3: 3} {
		found, err := EvaluateText(given, fakeScope{})
		if err != nil || found != want {
			t.Errorf("%v: %v %v", given, found, err)
		}
	}
	if IsExpression("[[x]") || !IsExpression("[x]") || IsExpression(3) {
		t.Error("IsExpression")
	}
}

func TestCallsInListsEveryCall(t *testing.T) {
	node, err := Parse("concat(field('a'), parameters('b').c[first(field('d'))])")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, called := range CallsIn(node) {
		names = append(names, called.Name)
	}
	if compactJSON(toList(names)) != `["concat","field","parameters","first","field"]` {
		t.Errorf("calls: %v", names)
	}
}

func toList(texts []string) []any {
	found := make([]any, len(texts))
	for index, text := range texts {
		found[index] = text
	}
	return found
}

// functionCases are expressions and what Azure gives for each, as JSON.
var functionCases = [][2]string{
	{"concat('a', 1, true, null)", `"a1True"`},
	{"concat(createArray(1), createArray(2, 3))", `[1,2,3]`},
	{"concat()", `""`},
	{"contains('Hello', 'ell')", `true`},
	{"contains('Hello', 'ELL')", `false`},
	{"contains(createArray('a'), 'a')", `true`},
	{"contains(createArray(1), true)", `true`},
	{"contains(createObject('Key', 1), 'key')", `true`},
	{"contains(createObject('Key', 1), 1)", `false`},
	{"empty('')", `true`},
	{"empty(null())", `true`},
	{"empty(createArray(1))", `false`},
	{"length(createObject('a', 1))", `1`},
	{"length('héllo')", `5`},
	{"first('abc')", `"a"`},
	{"first('')", `""`},
	{"first(createArray())", `null`},
	{"last(createArray(1, 2))", `2`},
	{"last(createArray())", `null`},
	{"last('abc')", `"c"`},
	{"last('')", `""`},
	{"skip('abcdef', 2)", `"cdef"`},
	{"skip(createArray(1, 2), 5)", `[]`},
	{"take(createArray(1, 2, 3), 2)", `[1,2]`},
	{"take('abc', -1)", `""`},
	{"split('a-b,c', createArray('-', ','))", `["a","b","c"]`},
	{"split('', ',')", `[""]`},
	{"indexOf('Hello', 'L')", `2`},
	{"lastIndexOf('Hello', 'L')", `3`},
	{"indexOf('Hello', 'z')", `-1`},
	{"lastIndexOf('Hello', 'z')", `-1`},
	{"indexOf(createArray('a', 'b'), 'b')", `1`},
	{"indexOf(createArray('a'), 'z')", `-1`},
	{"lastIndexOf(createArray('a', 'b', 'a'), 'a')", `2`},
	{"lastIndexOf(createArray('a'), 'z')", `-1`},
	{"startsWith('Hello', 'he')", `true`},
	{"endsWith('Hello', 'LO')", `true`},
	{"substring('Hello', 1, 3)", `"ell"`},
	{"substring('Hello', 2)", `"llo"`},
	{"substring('Hello', 2, null())", `"llo"`},
	{"replace('a-b', '-', '+')", `"a+b"`},
	{"padLeft(7, 3, '0')", `"007"`},
	{"padLeft('abcd', 2)", `"abcd"`},
	{"padLeft('a', 3)", `"  a"`},
	{"format('{0}-{1}', 'a', 2)", `"a-2"`},
	{"format('{01}', 'a', 'b')", `"b"`},
	{"join(createArray('a', 1), ',')", `"a,1"`},
	{"string(createObject('a', 1))", `"{\"a\":1}"`},
	{"string(2.0)", `"2"`},
	{"string(2.5)", `"2.5"`},
	{"string(json('1e400'))", `"inf"`},
	{"union(createObject('a', 1), createObject('b', 2))", `{"a":1,"b":2}`},
	{"union(createObject('a', 1), createObject('a', 2))", `{"a":2}`},
	{"union(createArray(1, 2), createArray(2, 3))", `[1,2,3]`},
	{"union(createArray(1, 1))", `[1]`},
	{"intersection(createArray(1, 2, 2), createArray(2, 3))", `[2]`},
	{"intersection(createObject('a', 1, 'b', 2), createObject('a', 1, 'b', 3))", `{"a":1}`},
	{"flatten(createArray(createArray(1), 2))", `[1,2]`},
	{"range(2, 3)", `[2,3,4]`},
	{"range(2, -3)", `[]`},
	{"array('a')", `["a"]`},
	{"array(createArray('a'))", `["a"]`},
	{"tryGet(createObject('a', createArray(1)), 'A', 0)", `1`},
	{"tryGet(createObject('a', 1), 'b')", `null`},
	{"tryGet(createObject('a', 1), 1)", `null`},
	{"tryGet(createArray(1), 5)", `null`},
	{"tryGet(createArray(1, 2), true)", `2`},
	{"tryGet(createArray(1, 2), false)", `1`},
	{"tryGet(createArray(1), 'a')", `null`},
	{"tryGet('a', 0)", `null`},
	{"objectKeys(createObject('a', 1))", `["a"]`},
	{"json('{\"a\": [1]}').a[0]", `1`},
	{"add(1, 2)", `3`},
	{"add(1, 2.5)", `3.5`},
	{"sub(5, 2)", `3`},
	{"sub(5.5, 2)", `3.5`},
	{"mul(2, 3)", `6`},
	{"mul(2, 1.5)", `3.0`},
	{"div(7, 2)", `3`},
	{"div(-7, 2)", `-3`},
	{"div(7.0, 2)", `3.5`},
	{"mod(-7, 2)", `-1`},
	{"max(1, 5, 3)", `5`},
	{"max(1, 1.0)", `1`},
	{"min(createArray(4, 2))", `2`},
	{"int('42')", `42`},
	{"int(' -4_2 ')", `-42`},
	{"int(4.7)", `4`},
	{"int(7)", `7`},
	{"float('2.5')", `2.5`},
	{"float(' 1_0.5e1 ')", `105.0`},
	{"float(2)", `2.0`},
	{"bool('TRUE')", `true`},
	{"bool(' false ')", `false`},
	{"bool(0)", `false`},
	{"bool(false)", `false`},
	{"and(true, true)", `true`},
	{"and(true, false)", `false`},
	{"and()", `true`},
	{"or(false, true)", `true`},
	{"or(false, false)", `false`},
	{"not(false)", `true`},
	{"coalesce(null(), 'b')", `"b"`},
	{"coalesce(null())", `null`},
	{"equals(1, 1)", `true`},
	{"equals(1, 1.0)", `true`},
	{"equals(true, 1)", `true`},
	{"equals('a', 'A')", `false`},
	{"equals(createArray(1), createArray(true))", `true`},
	{"equals(createObject('a', 1), createObject('A', 1))", `false`},
	{"less('a', 'b')", `true`},
	{"less('B', 'a')", `true`},
	{"less(1, 1.5)", `true`},
	{"lessOrEquals(2, 2)", `true`},
	{"greater(3, 2)", `true`},
	{"greaterOrEquals('b', 'a')", `true`},
	{"if(true, 'yes', substring('a', 0, 5))", `"yes"`},
	{"if(false, substring('a', 0, 5), 'no')", `"no"`},
	{"base64('hi')", `"aGk="`},
	{"base64ToString('aGk=')", `"hi"`},
	{"base64ToJson('eyJhIjogMX0=').a", `1`},
	{"uriComponent('a b/c~é')", `"a%20b%2Fc~%C3%A9"`},
	{"uriComponentToString('a%20b%C3%A9%zz%')", `"a bé%zz%"`},
	{"uriComponentToString('%E2%82')", `"�"`},
	{"uriComponentToString('%FF%FF')", `"��"`},
	{"uri('https://example.com/a/', 'b')", `"https://example.com/a/b"`},
	{"toLower('AB')", `"ab"`},
	{"toUpper('ab')", `"AB"`},
	{"trim('  a ')", `"a"`},
	{"true()", `true`},
	{"false()", `false`},
	{"null()", `null`},
	{"TOLOWER('A')", `"a"`},
	{"ipRangeContains('10.0.0.0/8', '10.1.0.0/16')", `true`},
	{"ipRangeContains('10.0.0.0/8', '11.0.0.0/16')", `false`},
	{"ipRangeContains('10.0.0.1-10.0.0.9', '10.0.0.10')", `false`},
	{"ipRangeContains('10.0.0.1 - 10.0.0.9', '10.0.0.5')", `true`},
	{"ipRangeContains('10.0.0.5', '10.0.0.5')", `true`},
	{"ipRangeContains('fd00::/8', 'fd00::1')", `true`},
	{"ipRangeContains('10.1.2.3/8', '10.255.255.255')", `true`},
	{"addDays('2026-01-31T00:00:00Z', 1)", `"2026-02-01T00:00:00.0000000Z"`},
	{"addDays('2026-01-31T00:00:00.12345678Z', -1)", `"2026-01-30T00:00:00.1234560Z"`},
	{"addDays('2026-01-31', 1)", `"2026-02-01T00:00:00.0000000Z"`},
	{"addDays('20260131T0100+01:00', 0)", `"2026-01-31T00:00:00.0000000Z"`},
	{"utcNow()", `"2026-12-01T10:00:00.1234560Z"`},
	{"utcNow('u')", `"2026-12-01 10:00:00Z"`},
	{"utcNow('d')", `"12/01/2026"`},
	{"utcNow('o')", `"2026-12-01T10:00:00.1234560Z"`},
	{"utcNow('yyyyMMdd-HHmmss')", `"20261201-100000"`},
	{"utcNow('yyyy-éé')", `"2026-éé"`},
	{"field('name')", `"stapp"`},
	{"field('tags').env", `"prd"`},
	{"current()", `"current None"`},
	{"current('x')", `"current x"`},
	{"requestContext().apiVersion", `"2023-01-01"`},
	{"policy().assignmentId", `"a"`},
	{"resourceGroup().name", `"rg-app"`},
	{"subscription().subscriptionId", `"s"`},
	{"createObject('a', 1)['A']", `1`},
}

func TestFunctionsGiveWhatAzureGives(t *testing.T) {
	for _, item := range functionCases {
		found, err := evaluate(item[0])
		if err != nil {
			t.Errorf("%s: %v", item[0], err)
			continue
		}
		if got := compactJSON(found); got != compactJSON(doc(t, item[1])) {
			t.Errorf("%s gives %s, want %s", item[0], got, item[1])
		}
	}
}

func TestParametersAndPropertyNamesInAnyCase(t *testing.T) {
	found, err := EvaluateText("[parameters('p').KEY]", fakeScope{parameters: obj(t, `{"p": {"key": "v"}}`)})
	if err != nil || found != "v" {
		t.Errorf("%v %v", found, err)
	}
}

func TestWhatAzureCannotEvaluateFailsTheEvaluation(t *testing.T) {
	for text, message := range map[string]string{
		"createObject('a', 1).b":               "has no property 'b'",
		"createArray(1)[3]":                    "outside an array of 1",
		"createArray(1)[-1]":                   "index -1 is outside",
		"createArray(1)['a']":                  "an array has no a string index 'a'",
		"int('ten')":                           "cannot read 'ten' as a whole number",
		"int(true)":                            "cannot read a boolean",
		"int(json('1e400'))":                   "cannot read inf",
		"int(createArray())":                   "int() needs a string, not an array",
		"float('x')":                           "cannot read 'x' as a number",
		"float('0x10')":                        "cannot read '0x10'",
		"float(true)":                          "cannot read a boolean",
		"bool('maybe')":                        "cannot read 'maybe'",
		"substring('ab', 1, 5)":                "reaches past the end of 'ab' (2 characters)",
		"substring(1, 0)":                      "needs a string",
		"substring('ab', 'x')":                 "needs a whole number",
		"substring('ab', 0, 'x')":              "needs a whole number",
		"if('yes', 1, 2)":                      "needs a boolean condition",
		"if(true, 1)":                          "takes 3 arguments",
		"div(1, 0)":                            "cannot divide by zero",
		"div('a', 1)":                          "div() needs numbers",
		"mod(1, 0)":                            "cannot divide by zero",
		"mod('a', 1)":                          "needs a whole number",
		"add('a', 1)":                          "needs numbers",
		"add(1, 'a')":                          "needs numbers",
		"max()":                                "needs at least one number",
		"max(1, 'a')":                          "needs numbers",
		"and(true, 'x')":                       "needs booleans",
		"not('x')":                             "needs booleans",
		"less(1, 'a')":                         "compares two numbers or two strings, not a number, a string",
		"contains(1, 'a')":                     "needs a string, array or object",
		"empty(1)":                             "needs a string, array or object",
		"length(1)":                            "needs a string, array or object",
		"first(1)":                             "needs a string or array",
		"last(1)":                              "needs a string or array",
		"skip(1, 1)":                           "needs a string or array",
		"take(1, 1)":                           "needs a string or array",
		"take('a', 'b')":                       "needs a whole number",
		"split('a', '')":                       "needs a delimiter",
		"split('a', createArray())":            "needs a delimiter",
		"split(1, ',')":                        "needs a string",
		"padLeft('a', 3, 'xy')":                "pads with one character",
		"padLeft('a', 99999999)":               "pads to at most",
		"padLeft('a', 'b')":                    "needs a whole number",
		"format('{1}', 'a')":                   "has no value for {1}",
		"format(1)":                            "needs a string",
		"join('a', ',')":                       "needs an array",
		"join(createArray(), 1)":               "needs a string",
		"union(createArray(), createObject())": "all of one kind",
		"union()":                              "all of one kind",
		"intersection(createArray(), createObject())": "all of one kind",
		"flatten('a')":                                "needs an array",
		"range('a', 1)":                               "needs a whole number",
		"range(1, 'a')":                               "needs a whole number",
		"range(0, 99999999)":                          "at most",
		"createObject('a')":                           "in pairs",
		"createObject(1, 2)":                          "needs a string",
		"objectKeys('a')":                             "needs an object",
		"json('{')":                                   "is not JSON",
		"json(1)":                                     "needs a string",
		"base64(1)":                                   "needs a string",
		"base64ToString('***')":                       "cannot decode",
		"base64ToString('aGk')":                       "cannot decode",
		"base64ToString('aG\nk=')":                    "cannot decode",
		"base64ToString('/w==')":                      "cannot decode",
		"uriComponent(1)":                             "needs a string",
		"uriComponentToString(1)":                     "needs a string",
		"uri(1, 'a')":                                 "needs a string",
		"uri('a', 1)":                                 "needs a string",
		"uri('%zz', 'a')":                             "cannot join",
		"ipRangeContains('', '10.0.0.1')":             "empty range",
		"ipRangeContains('10.0.0.0/8', '::1')":        "cannot compare IPv4 with IPv6",
		"ipRangeContains('10.0.0.9-10.0.0.1', 'x')":   "as an address range",
		"ipRangeContains('10.0.0.1-::1', '10.0.0.1')": "as an address range",
		"ipRangeContains('10.0.0.1-x', '10.0.0.1')":   "as an address range",
		"ipRangeContains('nonsense', '10.0.0.1')":     "as an address range",
		"ipRangeContains('10.0.0.0/33', '10.0.0.1')":  "as an address range",
		"ipRangeContains(1, '10.0.0.1')":              "needs a string",
		"addDays('soon', 1)":                          "is not an ISO 8601 date",
		"addDays('2026-13-01', 1)":                    "is not an ISO 8601 date",
		"addDays('2026-01-01T25:00', 1)":              "is not an ISO 8601 date",
		"addDays('2026-01-01T', 1)":                   "is not an ISO 8601 date",
		"addDays('2026-01-01T10:00+25:00', 1)":        "is not an ISO 8601 date",
		"addDays('2026-01-01T10:00x', 1)":             "is not an ISO 8601 date",
		"addDays(1, 1)":                               "is not a date and time",
		"addDays('2026-01-01', 'x')":                  "needs a whole number",
		"addDays('9999-12-31', 1)":                    "past the years",
		"addDays('2026-01-01', 99999999)":             "past the years",
		"toLower(1)":                                  "needs a string",
		"first()":                                     "was given nothing",
		"substring('a')":                              "takes from 2 to 3 argument(s), not 1",
		"format()":                                    "takes at least 1 argument(s), not 0",
		"field()":                                     "field() was given nothing",
		"field(1)":                                    "needs a string",
		"parameters(1)":                               "needs a string",
		"current(1)":                                  "needs a string",
		"utcNow(1)":                                   "needs a string",
		"true(1)":                                     "takes 0 argument(s), not 1",
	} {
		_, err := evaluate(text)
		failed(t, err, message)
	}
}

func TestFunctionsThatCannotBeEvaluatedAreRefusedByName(t *testing.T) {
	for text, message := range map[string]string{
		"resourceId('a', 'b')":     "a template function a policy rule cannot call",
		"listKeys('a', 'b')":       "a template function a policy rule cannot call",
		"listSecretsOfMine('a')":   "a template function a policy rule cannot call",
		"uniqueString('a')":        "cannot be evaluated offline",
		"nonsense('a')":            "is not a function a policy rule can call",
		"format('{0:N2}', 1)":      "cannot be evaluated offline",
		"utcNow('dddd')":           "cannot be evaluated offline",
		"utcNow('yyyy-xx')":        "cannot be evaluated offline",
		"concat(nonsense('a'), 1)": "is not a function",
	} {
		_, err := evaluate(text)
		inputError(t, err, message)
		if IsFailure(err) {
			t.Errorf("%s: a Failure", text)
		}
	}
}

func TestHelpersDescribeValues(t *testing.T) {
	kinds := []string{}
	for _, found := range []any{nil, true, whole(1), "a", []any{}, object{}} {
		kinds = append(kinds, kind(found))
	}
	if compactJSON(toList(kinds)) != `["null","a boolean","a number","a string","an array","an object"]` {
		t.Errorf("kinds: %v", kinds)
	}
	for found, want := range map[string]string{asText(nil): "", asText(false): "False", asText([]any{whole(1), "a"}): `[1,"a"]`,
		asText(2.0): "2", asText(1e20): "100000000000000000000", asText(0.5): "0.5",
		PolicyTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)): "2026-01-02T00:00:00.0000000Z"} {
		if found != want {
			t.Errorf("%q, want %q", found, want)
		}
	}
	if !has(object{{Key: "Name", Value: 1}}, "name") || has(object{{Key: "a", Value: 1}}, "b") {
		t.Error("has")
	}
}

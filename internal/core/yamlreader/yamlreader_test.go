package yamlreader

import (
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// What the shared cases do not reach: messages, hints and the limits. Each test here is
// one of the Python ldo's tests of core.yaml_reader, with its inputs and what it expects.

// grin is U+1F600, a character past the basic plane: two UTF-16 units, four UTF-8 bytes.
var grin = string(rune(0x1F600))

// read is the first document in text.
func read(t *testing.T, text string) any {
	t.Helper()
	parsed, err := Parse(text)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return parsed.Documents[0]
}

// refused is the error for text, which must be one that says where.
func refused(t *testing.T, text string) *NotYAMLError {
	t.Helper()
	_, err := Parse(text)
	var found *NotYAMLError
	if !errors.As(err, &found) {
		t.Fatalf("%q: got %v, want a NotYAMLError", text, err)
	}
	return found
}

// fromJSON is a document written as JSON, its whole numbers and floats told apart.
func fromJSON(t *testing.T, text string) any {
	t.Helper()
	found, err := yamltext.Decode([]byte(text), true)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return value.Normal(found)
}

func TestReads(t *testing.T) {
	cases := []struct{ text, want string }{
		{"a: !!str\n", `{"a": ""}`},
		{"a: &x\n  b: 1\nc: *x\n", `{"a": {"b": 1}, "c": {"b": 1}}`},
		{"a: !!map\n  b: 1\n", `{"a": {"b": 1}}`},
		{"a: &x\n- 1\nb: *x\n", `{"a": [1], "b": [1]}`},
		{"- &x\n- *x\n", `[null, null]`},
		{"--- !!map\na: 1\n", `{"a": 1}`},
		{"a: |-2\n    x\n", `{"a": "  x"}`},
		{"a: |+1\n  x\n\n", `{"a": " x\n\n"}`},
		{"? |\n  k\n: v\n", `{"k\n": "v"}`},
		{"?\n  long\n  key\n: v\n", `{"long key": "v"}`},
		{"[&a 1, *a, !!str 2, &b , *b]\n", `[1, 1, "2", null, null]`},
		{"{a: &x [1], b: *x, c: !!seq [], d: !!str}\n", `{"a": [1], "b": [1], "c": [], "d": ""}`},
		{"[? a : b, ? c, d]\n", `[{"a": "b"}, {"c": null}, "d"]`},
		{"{a: {b: c}, d}\n", `{"a": {"b": "c"}, "d": null}`},
		{"\"a\\\n\n  b\"\n", `"a\nb"`},
		{"'a\n\n\n  b'\n", `"a\n\nb"`},
		{"\"\\U0001F600\\x41\"\n", `"` + grin + `A"`},
		{"%YAML 1.2 # the version\n---\n1\n", `1`},
		{"--- # comment\n1\n", `1`},
		{"a:   # comment\n\n\n  b\n", `{"a": "b"}`},
		{"a: [1,\n# comment\n2]\n", `{"a": [1, 2]}`},
		{"- a\n  # comment\n- b\n", `["a", "b"]`},
		{"- a\n -b\n", `["a -b"]`},
		{">\n\n  a\n  b\n", `"\na b\n"`},
		{"...\na: 1\n", `{"a": 1}`},
		{"? a\nb: 1\n", `{"a": null, "b": 1}`},
		{"a: |", `{"a": ""}`},
		{"a: |+\n\n", `{"a": "\n"}`},
		{"{a: , b: 1}\n", `{"a": null, "b": 1}`},
		{"[a: ]\n", `[{"a": null}]`},
	}
	for _, found := range cases {
		t.Run(strconv.Quote(found.text), func(t *testing.T) {
			got, want := sharedcases.TypedShape(read(t, found.text)), sharedcases.TypedShape(fromJSON(t, found.want))
			if got != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestACommentEndsPlainText(t *testing.T) {
	// A comment ends plain text: the line after it lines up with nothing.
	if rule := refused(t, "a: b # c\n  d\n").Rule; rule != "not-yaml" {
		t.Error(rule)
	}
}

func TestRefuses(t *testing.T) {
	cases := []struct{ text, rule string }{
		{"a: !<tag:example.com,2000:x> 1\n", "tag"},
		{"a: !<tag:yaml.org,2002:str 1\n", "not-yaml"},
		{"a: !!str {b: 1}\n", "tag-value"},
		{"a: !!map 1\n", "tag-value"},
		{"a: & 1\n", "not-yaml"},
		{"a: * \n", "not-yaml"},
		{"a: \"\\U00110000\"\n", "not-yaml"},
		{"a: \"\\", "unclosed-quote"},
		{"a: \"x\n---\n\"\n", "unclosed-quote"},
		{"a: 'x\n...\n'\n", "unclosed-quote"},
		{"a: \"x\n", "unclosed-quote"},
		{"a: \"x", "unclosed-quote"},
		{"a: 'x", "unclosed-quote"},
		{"a: ?\n", "complex-key"},
		{"a: [1,\n---\n]\n", "not-yaml"},
		{"a: [1,", "not-yaml"},
		{"[a, , b]\n", "not-yaml"},
		{"[a]: b\n", "complex-key"},
		{"{[a]: b}\n", "complex-key"},
		{"{*x : b}\n", "unknown-alias"},
		{"a: &x 1\nb: {*x : c}\n", "complex-key"},
		{"a: &x 1\nb: [? *x]\n", "complex-key"},
		{"a: !<!> 1\n", "tag"},
		{"{&a b: c}\n", "complex-key"},
		{"[&a b: c]\n", "complex-key"},
		{"? [a]\n: b\n", "complex-key"},
		{"?\n: b\n", "complex-key"},
		{"a: ? b\n", "complex-key"},
		{"a: 1\n? [b]\n", "complex-key"},
		{"a: 1\n[b]: c\n", "complex-key"},
		{"\"a\n b\": c\n", "complex-key"},
		{"a: 'b' c\n", "not-yaml"},
		{"a: *x\n", "unknown-alias"},
		{"a: |9\n  x\n", "not-yaml"},
		{"%YAML 2.0\n---\n1\n", "directive"},
		{"%FOO\n---\n1\n", "directive"},
		{"%YAML 1.2\n1\n", "not-yaml"},
		{"a: !!int 1.5\n", "tag-value"},
		{"a: !!float abc\n", "tag-value"},
		{"a: !!bool 1\n", "tag-value"},
		{"a: !!null x\n", "tag-value"},
		{"a: ]\n", "not-yaml"},
		{"a: %x\n", "not-yaml"},
		{"[|]\n", "not-yaml"},
		{"- !!str &a &b x\n", "not-yaml"},
		{"&a\n&b x\n", "not-yaml"},
		{"a: !!str *x\n", "not-yaml"},
		{"a: !!seq\n", "tag-value"},
	}
	for _, found := range cases {
		t.Run(strconv.Quote(found.text), func(t *testing.T) {
			if rule := refused(t, found.text).Rule; rule != found.rule {
				t.Errorf("got the rule %s, want %s", rule, found.rule)
			}
		})
	}
}

func TestAnErrorSaysWhereAndWhy(t *testing.T) {
	err := refused(t, "a:\n  b: [1, 2\n")
	if err.Error() != "not YAML: the [ never closed by ] at line 2, column 6" {
		t.Error(err.Error())
	}
	if err.Line != 2 || err.Column != 6 || err.Rule != "not-yaml" {
		t.Errorf("%d, %d, %s", err.Line, err.Column, err.Rule)
	}
	// It is an Input error, as the Python's is an InputError.
	if !errs.Is(err, errs.Input) || errs.As(err) == nil || errs.As(err).Message != err.Error() {
		t.Error("not an Input error")
	}
}

func TestACustomTagIsNamedWithWhyItIsNotRead(t *testing.T) {
	err := refused(t, "Name: !Sub '${AWS::StackName}-bucket'\n")
	if err.Error() != "the tag !Sub at line 1, column 7: YAML 1.2's core schema has no such type" {
		t.Error(err.Error())
	}
	if !strings.Contains(err.Hint(), "CloudFormation's !Ref") || errs.HintOf(err) != err.Hint() {
		t.Error(err.Hint())
	}
}

func TestAQuestionMarkWithNoKeyPointsAtItself(t *testing.T) {
	for _, text := range []string{"?\n", "- ?\n", "[?]\n", "{? , a: 1}\n"} {
		err := refused(t, text)
		if err.Rule != "complex-key" || err.Line != 1 || err.Column != strings.Index(text, "?")+1 {
			t.Errorf("%q: %s at %d, %d", text, err.Rule, err.Line, err.Column)
		}
		if !strings.HasPrefix(err.Error(), "an explicit key (?) with no key") {
			t.Errorf("%q: %s", text, err.Error())
		}
	}
}

func TestATagOnNothingPointsAtTheTag(t *testing.T) {
	err := refused(t, "a: !!int\nb: 1\n")
	if err.Line != 1 || err.Column != 4 {
		t.Errorf("%d, %d", err.Line, err.Column)
	}
	if err.Error() != "the tag !!int on nothing at line 1, column 4: that is not a whole number" {
		t.Error(err.Error())
	}
}

func TestAYAML11TagSaysSoWithNoHint(t *testing.T) {
	err := refused(t, "a: !!binary aGk=\n")
	if !strings.HasSuffix(err.Error(), "YAML 1.1 had that type, but 1.2's core schema has not") {
		t.Error(err.Error())
	}
	if err.Hint() != "" {
		t.Error(err.Hint())
	}
}

func TestATabInTheIndentationIsNamedWithTheFix(t *testing.T) {
	err := refused(t, "a:\n  \tb: 1\n")
	if err.Rule != "tab-indent" || err.Line != 2 || err.Column != 3 {
		t.Errorf("%s at %d, %d", err.Rule, err.Line, err.Column)
	}
	if err.Hint() != "YAML indents with spaces only" {
		t.Error(err.Hint())
	}
}

func TestATabBeforeACommentOrOnAnEmptyLineIsFine(t *testing.T) {
	got := sharedcases.TypedShape(read(t, "a: 1\n\t# a comment\n\t\nb: 2\n"))
	if want := sharedcases.TypedShape(fromJSON(t, `{"a": 1, "b": 2}`)); got != want {
		t.Error(got)
	}
}

func TestAControlCharacterIsNamedByItsCode(t *testing.T) {
	err := refused(t, "a: \x1b[1m\n")
	if !strings.HasPrefix(err.Error(), "not YAML: a control character (U+001B) at line 1, column 4") {
		t.Error(err.Error())
	}
}

func TestAKeyGivenTwiceSaysWhereItWasFirst(t *testing.T) {
	parsed, err := Parse("a: 1\nb:\n  c: 2\n  c: 3\n")
	if err != nil || len(parsed.Notes) != 1 {
		t.Fatal(parsed.Notes, err)
	}
	note := parsed.Notes[0]
	if note.Line != 4 || note.Column != 3 || note.Severity != "warning" || note.Rule != "duplicate-key" {
		t.Errorf("%+v", note)
	}
	if !strings.HasPrefix(note.Message, `the key "c" again (first at line 3, column 3)`) {
		t.Error(note.Message)
	}
}

func TestAMergeDoesNotCountAsGivingAKeyTwice(t *testing.T) {
	parsed, err := Parse("b: &b {x: 1}\na:\n  <<: *b\n  x: 2\n")
	if err != nil || len(parsed.Notes) != 0 {
		t.Fatal(parsed.Notes, err)
	}
	merged, _ := value.At(parsed.Documents[0], value.Path{"a"})
	if got, want := sharedcases.TypedShape(merged), sharedcases.TypedShape(fromJSON(t, `{"x": 2}`)); got != want {
		t.Error(got)
	}
}

func TestAMergeOfAListOfAnythingButMapsIsRefused(t *testing.T) {
	if rule := refused(t, "a: &a [1]\nb:\n  <<: [*a]\n").Rule; rule != "merge" {
		t.Error(rule)
	}
}

func TestLineBreaksMayBeCR(t *testing.T) {
	got := sharedcases.TypedShape(read(t, "a: 1\rb: |\r  x\r"))
	if want := sharedcases.TypedShape(fromJSON(t, `{"a": 1, "b": "x\n"}`)); got != want {
		t.Error(got)
	}
}

func TestAnAliasIsTheValueItNamesNotACopy(t *testing.T) {
	document := read(t, "a: &x {b: [1]}\nc: *x\n")
	anchored, _ := value.At(document, value.Path{"a"})
	aliased, _ := value.At(document, value.Path{"c"})
	first, second := anchored.(yamltext.Ordered), aliased.(yamltext.Ordered)
	// The one map: in Go, the same entries in the same place.
	if &first[0] != &second[0] || len(first) != len(second) {
		t.Error("the alias is a copy of what it names")
	}
}

// limits lowers the limits for one test, as the Python's tests set its constants.
func limits(t *testing.T, aliases, depth int) {
	t.Helper()
	t.Cleanup(func() { aliasLimit, depthLimit = AliasLimit, DepthLimit })
	aliasLimit, depthLimit = aliases, depth
}

func TestAliasesPastTheLimitAreRefused(t *testing.T) {
	limits(t, 10, DepthLimit)
	err := refused(t, "a: &a [1, 2, 3]\nb: [*a, *a, *a]\n")
	if err.Rule != "alias-limit" || err.Line != 2 || err.Column != 13 {
		t.Errorf("%s at %d, %d", err.Rule, err.Line, err.Column)
	}
	if !strings.Contains(err.Hint(), "YAML bomb") {
		t.Error(err.Hint())
	}
	if err.Error() != "an alias at line 2, column 13: aliases here stand for more than 10 values" {
		t.Error(err.Error())
	}
}

func TestAnAliasCountsHowDeepItTakesADocument(t *testing.T) {
	limits(t, AliasLimit, 3)
	got := sharedcases.TypedShape(read(t, "a: &a [[1]]\n"))
	if want := sharedcases.TypedShape(fromJSON(t, `{"a": [[1]]}`)); got != want {
		t.Error(got)
	}
	err := refused(t, "a: &a [[1]]\nb: [*a]\n")
	if err.Rule != "too-deep" || err.Error() != "maps and lists nested more than 3 deep at line 2, column 5" {
		t.Errorf("%s: %s", err.Rule, err.Error())
	}
}

func TestAnAliasIsMeasuredOnce(t *testing.T) {
	var text strings.Builder
	text.WriteString("a: &a [x, y]\n")
	for number := range 500 {
		text.WriteString("k" + strconv.Itoa(number) + ": *a\n")
	}
	if document := read(t, text.String()).(yamltext.Ordered); len(document) != 501 {
		t.Error(len(document))
	}
}

func TestCoreValueTypesPlainText(t *testing.T) {
	if found, err := CoreValue("010"); found != json.Number("10") || err != nil {
		t.Error(found, err)
	}
	if found, _ := CoreValue("yes"); found != "yes" {
		t.Error(found)
	}
	if found, _ := CoreValue("-.inf"); !math.IsInf(found.(float64), -1) {
		t.Error(found)
	}
	if found, err := CoreValue(""); found != nil || err != nil {
		t.Error(found, err)
	}
}

func TestWhatTheWriterWritesTheReaderReadsBack(t *testing.T) {
	data := yamltext.Ordered{
		{Key: "words", Value: []any{
			"yes", "010", "12:30", "", " lead", "a: b", "#", "@x", string(rune(0x2028)), string(rune(0x85)),
		}},
		{Key: "text", Value: "line\n\nmore\n"},
		{Key: "numbers", Value: []any{
			json.Number("0"), json.Number("-1"), 1.5, 1e-07, 1e16, json.Number("12345678901234567890"),
		}},
		{Key: "nested", Value: []any{
			yamltext.Ordered{{Key: "a", Value: []any{}}, {Key: "b", Value: yamltext.Ordered{}}},
			[]any{[]any{nil, true}},
		}},
	}
	got := sharedcases.TypedShape(read(t, yamltext.Dumps(data, 2, nil)))
	if want := sharedcases.TypedShape(data); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Scanning, for checking --------------------------------------------------------------------

func TestScanKeepsEachPlainKeyAndValueOnceInOrder(t *testing.T) {
	text := "on: [n, {y: 2026-09-24}]\n? off\n: &a 12:30\nq: 'yes'\nt: !!str no\nu: |\n  yes\nv:\n"
	want := []Plain{
		{"on", 1, 1, true},
		{"n", 1, 6, false},
		{"y", 1, 10, true}, // a flow key, read as a value first
		{"2026-09-24", 1, 13, false},
		{"off", 2, 3, true},
		{"12:30", 3, 6, false}, // an anchor is no tag
		{"q", 4, 1, true},
		{"t", 5, 1, true},
		{"u", 6, 1, true},
		{"v", 8, 1, true},
	}
	got := Scan(text).Plains
	if len(got) != len(want) {
		t.Fatalf("%+v", got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("plain %d: got %+v, want %+v", index, got[index], want[index])
		}
	}
}

func TestScanGivesTheErrorAndWhatCameBeforeIt(t *testing.T) {
	found := Scan("a: 1\na: on\nb: !Ref x\nc: yes\n")
	if len(found.Notes) != 1 || found.Notes[0].Rule != "duplicate-key" {
		t.Errorf("%+v", found.Notes)
	}
	var texts []string
	for _, plain := range found.Plains {
		texts = append(texts, plain.Text)
	}
	if strings.Join(texts, ",") != "a,1,a,on,b" {
		t.Error(texts)
	}
	var err *NotYAMLError
	if !errors.As(found.Err, &err) {
		t.Fatalf("%v", found.Err)
	}
	if err.Rule != "tag" || err.Line != 3 || err.Column != 4 {
		t.Errorf("%s at %d, %d", err.Rule, err.Line, err.Column)
	}
	if err.Detail != "the tag !Ref: YAML 1.2's core schema has no such type" {
		t.Error(err.Detail)
	}
	if err.Error() != "the tag !Ref at line 3, column 4: "+err.Detail[14:] {
		t.Error(err.Error())
	}
}

func TestScanGivesAnInputWithNoDocumentOrAControlCharacterAsItsError(t *testing.T) {
	cases := []struct{ text, message string }{
		{"", "the input is empty"},
		{"# only this\n", "the input holds no document, only comments"},
		{
			"a: \x07\n",
			"not YAML: a control character (U+0007) at line 1, column 4: " +
				"YAML allows none in a file",
		},
	}
	for _, wanted := range cases {
		found := Scan(wanted.text)
		if len(found.Notes) != 0 || len(found.Plains) != 0 || found.Err == nil || found.Err.Error() != wanted.message {
			t.Errorf("%q: %+v", wanted.text, found)
		}
		if !errs.Is(found.Err, errs.Input) {
			t.Errorf("%q: not an Input error", wanted.text)
		}
	}
}

func TestScanReadsWhatParseReads(t *testing.T) {
	text := "a: 1\n---\n- [x, y]\n"
	if err := Scan(text).Err; err != nil {
		t.Error(err)
	}
	parsed, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	got := sharedcases.TypedShape(parsed.Documents)
	if want := sharedcases.TypedShape(fromJSON(t, `[{"a": 1}, [["x", "y"]]]`)); got != want {
		t.Error(got)
	}
}

// Places ------------------------------------------------------------------------------------

const placed = `base: &b {retry: 3, image: x}
job:
  <<: *b
  name: build
steps:
  - one
  - [a, {k: v}, x: y]
  -
empty:
? long
: value
alias: *b
`

func TestPlacesGiveWhereEachKeyAndValueWasWritten(t *testing.T) {
	cases := []struct {
		path         value.Path
		key          bool
		line, column int
	}{
		{value.Path{}, false, 1, 1},
		{value.Path{"base"}, false, 1, 7}, // the anchor, where the value starts
		{value.Path{"base"}, true, 1, 1},
		{value.Path{"base", "retry"}, false, 1, 18},
		{value.Path{"job", "retry"}, true, 1, 11}, // merged in: where the map it came from has it
		{value.Path{"job", "name"}, false, 4, 9},
		{value.Path{"steps", 0}, false, 6, 5},
		{value.Path{"steps", 0}, true, 6, 5}, // an item has no key: its own place
		{value.Path{"steps", 1, 1, "k"}, false, 7, 13},
		{value.Path{"steps", 1, 2, "x"}, true, 7, 17}, // a single pair in a flow list
		{value.Path{"steps", 1, 2, "x"}, false, 7, 20},
		{value.Path{"steps", 2}, false, 8, 3}, // an empty item: its dash
		{value.Path{"empty"}, false, 9, 1},    // an empty value: its key
		{value.Path{"long"}, true, 10, 1},
		{value.Path{"long"}, false, 11, 3},
		{value.Path{"alias", "image"}, false, 1, 28}, // an alias: where its anchor's node has it
		{value.Path{"missing"}, false, 1, 1},         // not there: the nearest place that is
		{value.Path{"steps", 9}, false, 6, 3},
	}
	places := Scan(placed).Places
	if places == nil {
		t.Fatal("no places")
	}
	for _, wanted := range cases {
		line, column := places.At(0, wanted.path, wanted.key)
		if line != wanted.line || column != wanted.column {
			t.Errorf("%v (key %v): got %d, %d, want %d, %d", wanted.path, wanted.key, line, column, wanted.line, wanted.column)
		}
	}
}

func TestPlacesStartEachDocumentWhereItsNodeDoes(t *testing.T) {
	found := Scan("--- 5\n--- \na: 1\n---\n- x\n")
	got := sharedcases.TypedShape(found.Documents)
	if want := sharedcases.TypedShape(fromJSON(t, `[5, {"a": 1}, ["x"]]`)); got != want {
		t.Error(got)
	}
	if found.Places == nil {
		t.Fatal("no places")
	}
	for number, want := range [][2]int{{1, 5}, {3, 1}, {5, 1}} {
		if line, column := found.Places.At(number, nil, false); line != want[0] || column != want[1] {
			t.Errorf("document %d: %d, %d", number, line, column)
		}
	}
	if line, column := found.Places.At(1, value.Path{"a"}, false); line != 3 || column != 4 {
		t.Errorf("%d, %d", line, column)
	}
}

func TestScanGivesNoDocumentsOrPlacesWithAnError(t *testing.T) {
	found := Scan("a: 1\nb: [\n")
	if len(found.Documents) != 0 || found.Places != nil || found.Err == nil {
		t.Errorf("%+v", found)
	}
}

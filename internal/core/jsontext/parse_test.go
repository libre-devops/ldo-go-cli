package jsontext

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// placed is a note's line, column and rule, as the tests list them.
type placed struct {
	line   int
	column int
	rule   string
}

func placedRules(notes []Note) []placed {
	found := make([]placed, len(notes))
	for index, note := range notes {
		found[index] = placed{note.Line, note.Column, note.Rule}
	}
	return found
}

func rulesOf(notes []Note) []string {
	rules := make([]string, len(notes))
	for index, note := range notes {
		rules[index] = note.Rule
	}
	return rules
}

// mustParse is the documents and notes of text that reads, each document written with
// its types kept.
func mustParse(t *testing.T, text string, repair bool) ([]string, []Note) {
	t.Helper()
	parsed, err := Parse(text, repair)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return typedAll(parsed.Documents), parsed.Notes
}

// mustNotParse is the error of text that does not read: a NotJSONError.
func mustNotParse(t *testing.T, text string, repair bool) *NotJSONError {
	t.Helper()
	_, err := Parse(text, repair)
	notJSON := AsNotJSON(err)
	if notJSON == nil {
		t.Fatalf("%q: got %v, want a NotJSONError", text, err)
	}
	return notJSON
}

// Strict reading ----------------------------------------------------------------------------

func TestJSONAndDocumentsOnLinesOfTheirOwnReadStrictly(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		documents []string
	}{
		{"one", `{"a": 1}`, []string{`{"a":i1}`}},
		{"json-lines", "{\"a\": 1}\n\n{\"b\": [1, 2]}\n", []string{`{"a":i1}`, `{"b":[i1,i2]}`}},
		{"pretty-back-to-back", "{\n  \"a\": 1\n}\n{\n  \"b\": 2\n}", []string{`{"a":i1}`, `{"b":i2}`}},
		{"scalars", "1\n2\n", []string{"i1", "i2"}},
		{"bom", BOM + `{"bom": true}`, []string{`{"bom":true}`}},
		{"a-string", `"text"`, []string{`"text"`}},
	}
	for _, found := range cases {
		t.Run(found.name, func(t *testing.T) {
			documents, notes := mustParse(t, found.text, false)
			if !reflect.DeepEqual(documents, found.documents) {
				t.Errorf("got %v, want %v", documents, found.documents)
			}
			if len(notes) != 0 {
				t.Errorf("notes: %v", notes)
			}
		})
	}
}

func TestStrictReadingSaysWhereItBrokeAndWhatRepairingWouldFix(t *testing.T) {
	cases := []struct {
		name       string
		text       string
		message    string
		repairable []string
	}{
		{"comment", "{\n  // why\n  \"a\": 1\n}", "at line 2, column 3", []string{"comment"}},
		// Python 3.13 points at the comma, 3.11 at the bracket: the line is enough.
		{"comma", `{"a": [1, 2,]}`, "at line 1", []string{"trailing-comma"}},
		{"quote", "{'a': 1}", "at line 1, column 2", []string{"single-quote"}},
		{"key-and-literal", `{a: 1, "b": True}`, "at line 1, column 2", []string{"bare-key", "literal"}},
		{"nan", `{"a": NaN}`, "NaN at line 1, column 7, which JSON cannot hold", []string{"non-finite"}},
		{"infinity", `{"a": -Infinity}`, "-Infinity at line 1, column 7", []string{"non-finite"}},
		{"together", `{"a": 1}{"b": 2}`, "a second document starts at line 1, column 9", []string{"run-together"}},
		{"hopeless", `{"a": 1,,}`, "at line 1, column 9", []string{"trailing-comma"}},
	}
	for _, found := range cases {
		t.Run(found.name, func(t *testing.T) {
			caught := mustNotParse(t, found.text, false)
			if !strings.HasPrefix(caught.Error(), "not JSON: ") || !strings.Contains(caught.Error(), found.message) {
				t.Errorf("got %q, want not JSON: ... %s", caught.Error(), found.message)
			}
			if !reflect.DeepEqual(caught.Repairable, found.repairable) {
				t.Errorf("repairable %v, want %v", caught.Repairable, found.repairable)
			}
			// Repairing two commas in a row drops one: it helps, but does not give JSON.
			if want := !strings.Contains(found.text, "1,,"); caught.Complete != want {
				t.Errorf("complete %v, want %v", caught.Complete, want)
			}
		})
	}
}

// Python 3.13's own words for a trailing comma, and the comma it points at.
func TestATrailingCommaIsSaidAsPythonSaysIt(t *testing.T) {
	caught := mustNotParse(t, `{"a": [1, 2,]}`, false)
	if want := "not JSON: Illegal trailing comma before end of array at line 1, column 12"; caught.Error() != want {
		t.Errorf("got %q, want %q", caught.Error(), want)
	}
}

func TestNothingToReadIsItsOwnError(t *testing.T) {
	for _, text := range []string{" \n", BOM + "  ", "", "\u00a0\x1f\u3000"} {
		for _, repair := range []bool{false, true} {
			_, err := Parse(text, repair)
			if !errs.Is(err, errs.Input) || err.Error() != "the input is empty" || AsNotJSON(err) != nil {
				t.Errorf("%q: got %v, want the input is empty", text, err)
			}
		}
	}
}

func TestADuplicateKeyIsReadAsTheLastAndWarnedOfWhereItIs(t *testing.T) {
	documents, notes := mustParse(t, "{\n  \"a\": 1,\n  \"a\": 2,\n  \"A\": 3\n}", false)
	if want := []string{`{"a":i2,"A":i3}`}; !reflect.DeepEqual(documents, want) {
		t.Errorf("got %v, want %v", documents, want)
	}
	if want := []placed{{3, 3, "duplicate-key"}}; !reflect.DeepEqual(placedRules(notes), want) {
		t.Fatalf("got %v, want %v", notes, want)
	}
	if !strings.Contains(notes[0].Message, "first at line 2, column 3") || notes[0].Severity != "warning" {
		t.Errorf("got %+v", notes[0])
	}
	want := `the key "a" again (first at line 2, column 3): a reader keeps one, most often the last, and says nothing`
	if notes[0].Message != want {
		t.Errorf("got %q, want %q", notes[0].Message, want)
	}
}

// Repairing ---------------------------------------------------------------------------------

const messy = `{
  // a comment
  name: 'Ana \'A\' "Analyst"',  /* block
  comment */ 'active': True,
  "manager": None, "score": NaN, "floor": -Infinity, "gone": undefined,
  "tags": ['a', "b",],
}{"next": false}
`

func TestRepairingFixesWhatPeoplePasteAndNotesEachFixWhereItWas(t *testing.T) {
	documents, notes := mustParse(t, messy, true)
	wantDocuments := []string{
		`{"name":"Ana 'A' \"Analyst\"","active":true,"manager":null,"score":null,"floor":null,"gone":null,"tags":["a","b"]}`,
		`{"next":false}`,
	}
	if !reflect.DeepEqual(documents, wantDocuments) {
		t.Errorf("got %v, want %v", documents, wantDocuments)
	}
	want := []placed{
		{2, 3, "comment"},
		{3, 3, "bare-key"},
		{3, 9, "single-quote"},
		{3, 33, "comment"},
		{4, 14, "single-quote"},
		{4, 24, "literal"},
		{5, 14, "literal"},
		{5, 29, "non-finite"},
		{5, 43, "non-finite"},
		{5, 62, "literal"},
		{6, 12, "single-quote"},
		{6, 20, "trailing-comma"},
		{6, 22, "trailing-comma"},
		{7, 2, "run-together"},
	}
	if !reflect.DeepEqual(placedRules(notes), want) {
		t.Errorf("got %v, want %v", placedRules(notes), want)
	}
	messages := []string{}
	for _, note := range notes {
		if note.Severity != "fixed" {
			t.Errorf("a repair of severity %s: %+v", note.Severity, note)
		}
		messages = append(messages, note.Message)
	}
	wantMessages := []string{
		"removed a comment",
		"quoted the key name",
		"double-quoted a single-quoted string",
		"removed a comment",
		"double-quoted a single-quoted string",
		"True became true",
		"None became null",
		"NaN became null",
		"-Infinity became null",
		"undefined became null",
		"double-quoted a single-quoted string",
		"removed a trailing comma",
		"removed a trailing comma",
		"split documents run together on one line",
	}
	if !reflect.DeepEqual(messages, wantMessages) {
		t.Errorf("got %q, want %q", messages, wantMessages)
	}
}

func TestRepairingLeavesAloneWhatOnlyLooksLikeAProblemInsideStrings(t *testing.T) {
	text := `{"url": "https://example.com/a,b", "say": "True // NaN, 'x'", "n": -0.5e3}`
	documents, notes := mustParse(t, text, true)
	want := []string{`{"url":"https://example.com/a,b","say":"True // NaN, 'x'","n":f-500.0}`}
	if !reflect.DeepEqual(documents, want) || len(notes) != 0 {
		t.Errorf("got %v with %v, want %v", documents, notes, want)
	}
}

func TestSingleQuotedEscapesReadAsJavaScriptDoes(t *testing.T) {
	documents, _ := mustParse(t, `['tab\there', 'quote\'s', 'unknown \q', 'slash \\ end']`, true)
	if want := []string{`["tab\there","quote's","unknown q","slash \\ end"]`}; !reflect.DeepEqual(documents, want) {
		t.Errorf("got %v, want %v", documents, want)
	}
}

func TestACommentBetweenTwoValuesDoesNotJoinThem(t *testing.T) {
	caught := mustNotParse(t, "[1/**/2]", true)
	if want := "not JSON, even repaired: Expecting ',' delimiter at line 1, column 7"; caught.Error() != want {
		t.Errorf("got %q, want %q", caught.Error(), want)
	}
}

func TestWhatRepairingCannotFixIsReportedWhereItWasInTheTextAsGiven(t *testing.T) {
	caught := mustNotParse(t, "{\n  // fine\n  'a': 1,\n  b: oops\n}", true)
	if want := "not JSON, even repaired: Expecting value at line 4, column 6"; caught.Error() != want {
		t.Errorf("got %q, want %q", caught.Error(), want)
	}
	if len(caught.Repairable) != 0 || caught.Complete {
		t.Errorf("repairable %v, complete %v", caught.Repairable, caught.Complete)
	}
}

func TestARepairedDuplicateKeyIsStillWarnedOf(t *testing.T) {
	documents, notes := mustParse(t, "{a: 1, a: 2}", true)
	if want := []string{`{"a":i2}`}; !reflect.DeepEqual(documents, want) {
		t.Errorf("got %v, want %v", documents, want)
	}
	if want := []string{"bare-key", "bare-key", "duplicate-key"}; !reflect.DeepEqual(rulesOf(notes), want) {
		t.Errorf("got %v, want %v", rulesOf(notes), want)
	}
}

func TestTheRepairableRulesEachHaveWordsForAHint(t *testing.T) {
	want := []string{"comment", "trailing-comma", "single-quote", "bare-key", "literal", "non-finite", "run-together"}
	rules := []string{}
	for _, fixable := range Repairable {
		rules = append(rules, fixable.Rule)
		words, found := RepairableWords(fixable.Rule)
		if !found || words == "" || words != fixable.Words {
			t.Errorf("%s has no words", fixable.Rule)
		}
	}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("got %v, want %v", rules, want)
	}
	if words, _ := RepairableWords("literal"); words != "Python's True, False and None, and JavaScript's undefined" {
		t.Error(words)
	}
	if _, found := RepairableWords("duplicate-key"); found {
		t.Error("repairing does not fix a key given twice")
	}
}

func TestStrayWordsAreNotTakenForDocumentsRunTogether(t *testing.T) {
	caught := mustNotParse(t, "{\"a\": 1}\nnot json\n", false)
	if len(caught.Repairable) != 0 {
		t.Errorf("repairable %v", caught.Repairable)
	}
	if got := rulesOf(Check("{\"a\": 1}\nnot json\n", nil)); !reflect.DeepEqual(got, []string{"not-json"}) {
		t.Errorf("got %v", got)
	}
	if got := rulesOf(Check("true false", nil)); !reflect.DeepEqual(got, []string{"run-together"}) {
		t.Errorf("got %v", got)
	}
}

// The error ---------------------------------------------------------------------------------

func TestANotJSONErrorIsAnInputError(t *testing.T) {
	_, err := Parse("{'a': 1}", false)
	wrapped := fmt.Errorf("rules.json: %w", err)
	if !errs.Is(wrapped, errs.Input) || errs.Is(wrapped, errs.NotFound) {
		t.Error("not an input error once wrapped")
	}
	want := "not JSON: Expecting property name enclosed in double quotes at line 1, column 2"
	if found := errs.As(wrapped); found == nil || found.Message != want || found.Hint != "" {
		t.Errorf("got %+v, want the message %q", found, want)
	}
	caught := AsNotJSON(wrapped)
	if caught == nil || caught.Error() != want || !caught.Complete {
		t.Fatalf("got %+v", caught)
	}
	if !reflect.DeepEqual(caught.Repairable, []string{"single-quote"}) {
		t.Errorf("repairable %v", caught.Repairable)
	}
	if AsNotJSON(errs.Inputf("the input is empty")) != nil || AsNotJSON(nil) != nil {
		t.Error("an error of another kind is not a NotJSONError")
	}
}

// Columns are counted in characters, as Python counts them, not in bytes.
func TestPlacesAreCountedInCharacters(t *testing.T) {
	caught := mustNotParse(t, "[\"\u00e9\u00e9\U0001f600\", oops]", false)
	if want := "not JSON: Expecting value at line 1, column 9"; caught.Error() != want {
		t.Errorf("got %q, want %q", caught.Error(), want)
	}
	_, notes := mustParse(t, "/* \U0001f600 */ {'\u00e9': 1,} ['\U0001f600']", true)
	want := []placed{{1, 1, "comment"}, {1, 10, "single-quote"}, {1, 16, "trailing-comma"}, {1, 19, "run-together"}, {1, 20, "single-quote"}}
	if !reflect.DeepEqual(placedRules(notes), want) {
		t.Errorf("got %v, want %v", placedRules(notes), want)
	}
}

// What only this reader has to decide: where Python raises what it does not mean to. ---------

// A word that starts as NaN or Infinity does is no repair, and Python's reader raises
// its own _Constant for it, uncaught: here it is an error like any other.
func TestANumberJSONCannotHoldInsideAWordIsAnError(t *testing.T) {
	caught := mustNotParse(t, "NaNx", false)
	if caught.Error() != "not JSON: NaN, which JSON cannot hold" || len(caught.Repairable) != 0 || caught.Complete {
		t.Errorf("got %q %v %v", caught.Error(), caught.Repairable, caught.Complete)
	}
	caught = mustNotParse(t, "[1,] Infinityy", false)
	if caught.Error() != "not JSON: Illegal trailing comma before end of array at line 1, column 3" ||
		!reflect.DeepEqual(caught.Repairable, []string{"trailing-comma"}) || caught.Complete {
		t.Errorf("got %q %v %v", caught.Error(), caught.Repairable, caught.Complete)
	}
	caught = mustNotParse(t, "// why\n[1, -Infinity_]", true)
	if want := "not JSON, even repaired: -Infinity at line 2, column 5, which JSON cannot hold"; caught.Error() != want {
		t.Errorf("got %q, want %q", caught.Error(), want)
	}
	notes := Check("// why\n[1, -Infinity_]", nil)
	want := []Note{
		{1, 1, "error", "comment", "a comment: JSON has none"},
		{2, 5, "error", "not-json", "not JSON: -Infinity, which JSON cannot hold"},
	}
	if !reflect.DeepEqual(notes, want) {
		t.Errorf("got %v, want %v", notes, want)
	}
}

// CPython reads 9998 arrays inside one another and no more: the error is placed where the
// document starts.
func TestNestingDeeperThanPythonReadsIsAnError(t *testing.T) {
	deepest := strings.Repeat("[", maxDepth) + strings.Repeat("]", maxDepth)
	if _, err := Parse(deepest, false); err != nil {
		t.Fatalf("%d deep: %v", maxDepth, err)
	}
	if notes := Check(deepest, nil); len(notes) != 0 {
		t.Errorf("%d deep: %v", maxDepth, notes)
	}
	deeper := "\n" + strings.Repeat(`{"a":`, maxDepth) + "[1]" + strings.Repeat("}", maxDepth)
	const wantMessage = "Nested too deep to read at line 2, column 1"
	if caught := mustNotParse(t, deeper, false); caught.Error() != "not JSON: "+wantMessage || len(caught.Repairable) != 0 {
		t.Errorf("got %q %v", caught.Error(), caught.Repairable)
	}
	if caught := mustNotParse(t, deeper, true); caught.Error() != "not JSON, even repaired: "+wantMessage {
		t.Errorf("got %q", caught.Error())
	}
	want := []Note{{2, 1, "error", "not-json", "not JSON: Nested too deep to read"}}
	if notes := Check(deeper, nil); !reflect.DeepEqual(notes, want) {
		t.Errorf("got %v, want %v", notes, want)
	}
	if _, err := Loads(deeper); !TooDeep(err) || err.Error() != "Nested too deep to read: line 2 column 1 (char 1)" {
		t.Errorf("loaded: %v", err)
	}
	if _, err := Loads("["); TooDeep(err) || TooDeep(nil) {
		t.Errorf("%v is not of nesting", err)
	}
	if expanded, count := Expand(deeper); expanded != deeper || count != 0 {
		t.Errorf("a string nested too deep was unpacked %d time(s)", count)
	}
}

// Python's int() reads no more than 4300 digits, so its json raises a ValueError for a
// longer whole number, uncaught. Reading takes one of any size here.
func TestAWholeNumberOfAnySizeIsRead(t *testing.T) {
	long := strings.Repeat("7", 5000)
	documents, notes := mustParse(t, "["+long+", -"+long+"]", false)
	if want := []string{"[i" + long + ",i-" + long + "]"}; !reflect.DeepEqual(documents, want) || len(notes) != 0 {
		t.Errorf("got %.40s... with %v", documents, notes)
	}
	if documents, _ := mustParse(t, "{a: "+long+",}", true); documents[0] != `{"a":i`+long+"}" {
		t.Errorf("got %.40s...", documents)
	}
	if notes := Check(long, nil); len(notes) != 0 {
		t.Errorf("got %v", notes)
	}
}

package fieldpaths

import (
	"fmt"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// rule is the document the Python's tests read: test_field_paths.py's RULE.
const rule = `{
	"display_name": "Certutil download",
	"alert": {
		"severity": "medium",
		"mitre": [
			{"tactic": "CommandAndControl", "techniques": ["T1105"]},
			{"tactic": "Execution"},
			{"techniques": []}
		]
	},
	"@odata.context": "https://graph.microsoft.com/v1.0/$metadata",
	"display name": "spaced",
	"empty": {},
	"none": []
}`

// document is JSON read into the shape every document has.
func document(t *testing.T, text string) any {
	t.Helper()
	decoded, err := yamltext.Decode([]byte(text), true)
	if err != nil {
		t.Fatalf("%s is not JSON: %v", text, err)
	}
	return value.Normal(decoded)
}

func parsed(t *testing.T, path string) []Step {
	t.Helper()
	steps, err := Parse(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return steps
}

// sameSteps reports whether two paths are the same steps: a Step is compared with ==.
func sameSteps(first, second []Step) bool {
	if len(first) != len(second) {
		return false
	}
	for index := range first {
		if first[index] != second[index] {
			return false
		}
	}
	return true
}

// sameMatches fails unless got is want: the same paths, each with the same value.
func sameMatches(t *testing.T, got, want []Match) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d matches %v, want %d %v", len(got), got, len(want), want)
	}
	for index := range want {
		if got[index].Path != want[index].Path {
			t.Errorf("match %d is at %s, want %s", index, got[index].Path, want[index].Path)
		}
		if sharedcases.TypedShape(got[index].Value) != sharedcases.TypedShape(want[index].Value) {
			t.Errorf("match %d is %v, want %v", index, got[index].Value, want[index].Value)
		}
	}
}

func TestPathsReadAsJqWouldWriteThem(t *testing.T) {
	cases := []struct {
		path  string
		steps []Step
	}{
		{"query", []Step{Key("query")}},
		{".query", []Step{Key("query")}},
		{"alert.mitre[0].tactic", []Step{Key("alert"), Key("mitre"), Index(0), Key("tactic")}},
		{"items[-1]", []Step{Key("items"), Index(-1)}},
		{"items[].name", []Step{Key("items"), Every(), Key("name")}},
		{`["@odata.context"]`, []Step{Key("@odata.context")}},
		{"['display name']", []Step{Key("display name")}},
		{`["say \"hi\""]`, []Step{Key(`say "hi"`)}},
		{"$connections.office365", []Step{Key("$connections"), Key("office365")}},
		{".", []Step{}},
	}
	for _, item := range cases {
		t.Run(item.path, func(t *testing.T) {
			steps, err := Parse(item.path)
			if err != nil {
				t.Fatal(err)
			}
			if steps == nil || !sameSteps(steps, item.steps) {
				t.Errorf("got %v, want %v", steps, item.steps)
			}
		})
	}
}

func TestAPathThatCannotBeReadSaysWhere(t *testing.T) {
	cases := []struct {
		path      string
		character int
	}{{"a..b", 2}, {"a[0]b", 5}, {"a[x]", 2}, {"a b", 2}, {`a["b`, 2}, {"a.", 2}, {"[", 1}}
	for _, item := range cases {
		t.Run(item.path, func(t *testing.T) {
			_, err := Parse(item.path)
			if !errs.Is(err, errs.Input) {
				t.Fatalf("got %v, want an input error", err)
			}
			if !strings.HasSuffix(err.Error(), fmt.Sprintf("at character %d", item.character)) {
				t.Error(err)
			}
			if !strings.Contains(errs.HintOf(err), "items[0]") || errs.HintOf(err) != Syntax {
				t.Error(errs.HintOf(err))
			}
		})
	}
}

func TestAnEmptyPathIsRefused(t *testing.T) {
	_, err := Parse("")
	if !errs.Is(err, errs.Input) || err.Error() != "the field path is empty" || errs.HintOf(err) != Syntax {
		t.Fatal(err)
	}
}

func TestResolveFindsEachValueAndNamesWhereItWas(t *testing.T) {
	data := document(t, rule)
	cases := []struct {
		path  string
		found []Match
	}{
		{"alert.severity", []Match{{"alert.severity", "medium"}}},
		{"alert.mitre[1].tactic", []Match{{"alert.mitre[1].tactic", "Execution"}}},
		{"alert.mitre[-1]", []Match{{"alert.mitre[2]", document(t, `{"techniques": []}`)}}},
		{"alert.mitre[].tactic", []Match{
			{"alert.mitre[0].tactic", "CommandAndControl"},
			{"alert.mitre[1].tactic", "Execution"},
		}},
		{"alert.mitre[].techniques[]", []Match{{"alert.mitre[0].techniques[0]", "T1105"}}},
		{`["@odata.context"]`, []Match{{`["@odata.context"]`, "https://graph.microsoft.com/v1.0/$metadata"}}},
		{"['display name']", []Match{{`["display name"]`, "spaced"}}},
		{".", []Match{{".", data}}},
	}
	for _, item := range cases {
		t.Run(item.path, func(t *testing.T) {
			found, err := Resolve(data, parsed(t, item.path))
			if err != nil {
				t.Fatal(err)
			}
			sameMatches(t, found, item.found)
		})
	}
}

func TestEveryOnAnObjectTakesEachValue(t *testing.T) {
	found, err := Resolve(document(t, `{"a": 1, "b.c": 2}`), parsed(t, "[]"))
	if err != nil {
		t.Fatal(err)
	}
	sameMatches(t, found, []Match{{"a", value.Whole(1)}, {`["b.c"]`, value.Whole(2)}})
}

func TestNothingFoundSaysWhatIsThereInstead(t *testing.T) {
	data := document(t, rule)
	cases := []struct{ path, message, hint string }{
		{"qurey", "nothing at qurey", "the document is an object with: display_name, alert,"},
		{"alert.mitre[3]", "nothing at alert.mitre[3]", "alert.mitre is a list of 3: [0] to [2]"},
		{"alert.severity.x", "nothing at alert.severity.x", "a string, with no keys or items"},
		{"alert.mitre[].nope", "nothing at alert.mitre[].nope", "alert.mitre[0] is an object"},
		{"empty.x", "nothing at empty.x", "empty is an empty object"},
		{"none[0]", "nothing at none[0]", "none is an empty list"},
	}
	for _, item := range cases {
		t.Run(item.path, func(t *testing.T) {
			found, err := Resolve(data, parsed(t, item.path))
			if !errs.Is(err, errs.NotFound) || found != nil {
				t.Fatalf("got %v and %v, want a not found error", found, err)
			}
			if err.Error() != item.message {
				t.Errorf("got %q, want %q", err.Error(), item.message)
			}
			if !strings.Contains(errs.HintOf(err), item.hint) {
				t.Errorf("the hint %q has no %q", errs.HintOf(err), item.hint)
			}
		})
	}
}

func TestABigObjectNamesSomeOfItsKeys(t *testing.T) {
	big := yamltext.Ordered{}
	for number := range 25 {
		big = big.Set(fmt.Sprintf("k%d", number), value.Whole(int64(number)))
	}
	_, err := Resolve(big, parsed(t, "missing"))
	if !errs.Is(err, errs.NotFound) || !strings.HasSuffix(errs.HintOf(err), "k19 and 5 more") {
		t.Fatalf("%v: %s", err, errs.HintOf(err))
	}
}

func TestTheHintNamesAScalarKind(t *testing.T) {
	cases := []struct {
		held any
		kind string
	}{
		{nil, "null"}, {true, "true or false"}, {value.Whole(3), "a number"},
		{1.5, "a number"}, {"x", "a string"},
	}
	for _, item := range cases {
		t.Run(item.kind, func(t *testing.T) {
			_, err := Resolve(yamltext.Ordered{{Key: "a", Value: item.held}}, parsed(t, "a.b"))
			if !errs.Is(err, errs.NotFound) || !strings.Contains(errs.HintOf(err), "a is "+item.kind) {
				t.Fatalf("%v: %s", err, errs.HintOf(err))
			}
		})
	}
}

func TestDisplayWritesAPathParseReadsBack(t *testing.T) {
	for _, path := range []string{"alert.mitre[].tactic", `a["b.c"][-1]`, `["say \"hi\""]`, "."} {
		steps := parsed(t, path)
		if again := parsed(t, Display(steps)); !sameSteps(again, steps) {
			t.Errorf("%s: read back as %v, not %v", path, again, steps)
		}
	}
}

// What the Python's tests do not hold, and a port can get wrong.

func TestPositionsCountCharactersNotBytes(t *testing.T) {
	cases := []struct{ path, message string }{
		{"é.ü[0]x", "cannot read the field path 'é.ü[0]x' at character 7"},
		{"日本 語", "cannot read the field path '日本 語' at character 3"},
		{"a\U000000a0b", "cannot read the field path 'a\\xa0b' at character 2"},
		{"😀\U0000200b x", "cannot read the field path '😀\\u200b x' at character 3"},
		{"a.\U00003000", "cannot read the field path 'a.\\u3000' at character 2"},
		{"a\U000e0001 b", "cannot read the field path 'a\\U000e0001 b' at character 3"},
		{"a\U00000085", "cannot read the field path 'a\\x85' at character 2"},
		{"it's a", `cannot read the field path "it's a" at character 3`},
		{"a\tb", "cannot read the field path 'a\\tb' at character 2"},
		{`["a\`, `cannot read the field path '["a\\' at character 1`},
		{" ", "cannot read the field path ' ' at character 1"},
	}
	for _, item := range cases {
		_, err := Parse(item.path)
		if !errs.Is(err, errs.Input) || err.Error() != item.message {
			t.Errorf("%q: got %v, want %s", item.path, err, item.message)
		}
	}
}

func TestAnItemsNumberIsAsPythonReadsAnInt(t *testing.T) {
	cases := []struct {
		path, display string
		found         bool
	}{
		{"a[-0]", "a[0]", true}, {"a[001]", "a[1]", true}, {"a[-002]", "a[-2]", true},
		{"a[2]", "a[2]", false}, {"a[-3]", "a[-3]", false},
		{"a[99999999999999999999999]", "a[99999999999999999999999]", false},
		{"a[-99999999999999999999999]", "a[-99999999999999999999999]", false},
	}
	list := document(t, `{"a": [1, 2]}`)
	for _, item := range cases {
		steps := parsed(t, item.path)
		if got := Display(steps); got != item.display {
			t.Errorf("%s: written back as %s, want %s", item.path, got, item.display)
		}
		_, err := Resolve(list, steps)
		if item.found != (err == nil) || (err != nil && err.Error() != "nothing at "+item.display) {
			t.Errorf("%s: %v", item.path, err)
		}
	}
	if steps := parsed(t, "a[-0]"); steps[1] != Index(0) {
		t.Error("[-0] is the first item")
	}
	// Python's int refuses to read more than 4300 digits, with a traceback: here a number
	// of any length is a number, of no item.
	long := "a[" + strings.Repeat("9", 5000) + "]"
	if _, err := Resolve(list, parsed(t, long)); err == nil || err.Error() != "nothing at "+long {
		t.Error("a very long number names no item")
	}
	if wholeNumber("x") != "x" {
		t.Error("what is not a number is left as it is")
	}
}

func TestTheWholeDocumentWithSpaceAroundTheDot(t *testing.T) {
	for _, path := range []string{" . ", "\t.\n", "\x1f.\U000000a0", "\U00003000."} {
		if steps := parsed(t, path); len(steps) != 0 || Display(steps) != "." {
			t.Errorf("%q: %v", path, steps)
		}
	}
}

func TestTheValuesFoundAreTheDocumentsOwn(t *testing.T) {
	data := document(t, `{"a": {"b": 1}}`)
	found, err := Resolve(data, parsed(t, "a"))
	if err != nil {
		t.Fatal(err)
	}
	found[0].Value.(yamltext.Ordered)[0].Value = "changed"
	if held, _ := value.At(data, value.Path{"a", "b"}); held != "changed" {
		t.Error("a match's value is the document's own, as the Python's is")
	}
}

func TestAHintIsNotAFormat(t *testing.T) {
	_, err := Resolve(document(t, `{"100%s": 1, "%d": 2}`), parsed(t, `["%v"].x`))
	if err == nil || err.Error() != "nothing at %v" {
		t.Fatal(err)
	}
	if got := errs.HintOf(err); got != "the document is an object with: 100%s, %d" {
		t.Error(got)
	}
	_, err = Parse("%s %d")
	if err == nil || err.Error() != "cannot read the field path '%s %d' at character 3" {
		t.Error(err)
	}
}

func TestSpaceIsWhatPythonCallsSpace(t *testing.T) {
	// Every character Python's \s matches in a str, and str.strip takes off.
	spaces := map[rune]bool{}
	for _, char := range []rune{
		0x9, 0xa, 0xb, 0xc, 0xd, 0x1c, 0x1d, 0x1e, 0x1f, 0x20, 0x85, 0xa0, 0x1680, 0x2000,
		0x2001, 0x2002, 0x2003, 0x2004, 0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200a,
		0x2028, 0x2029, 0x202f, 0x205f, 0x3000,
	} {
		spaces[char] = true
	}
	for char := rune(0); char <= 0x10ffff; char++ {
		if isSpace(char) != spaces[char] {
			t.Fatalf("U+%04X: %v", char, isSpace(char))
		}
	}
}

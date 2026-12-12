package jsontext

import (
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

func TestExpandUnpacksJSONHeldInStringsHoweverDeep(t *testing.T) {
	inner := Dumps(yamltext.Ordered{{Key: "actions", Value: yamltext.Ordered{{Key: "Compose", Value: yamltext.Ordered{{Key: "inputs", Value: "[1, 2]"}}}}}}, 0)
	data := yamltext.Ordered{{Key: "properties", Value: yamltext.Ordered{
		{Key: "definition", Value: inner},
		{Key: "expression", Value: "[concat('a', 'b')]"},
	}}}
	expanded, count := Expand(data)
	if count != 2 {
		t.Errorf("unpacked %d, want 2", count)
	}
	want := `{"properties":{"definition":{"actions":{"Compose":{"inputs":[i1,i2]}}},"expression":"[concat('a', 'b')]"}}`
	if got := typed(expanded); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// What was given is left as it was.
	if held := typed(data); !strings.Contains(held, `"definition":"{\"actions\"`) {
		t.Errorf("the value given was changed: %s", held)
	}
}

func TestExpandLeavesOtherStringsAlone(t *testing.T) {
	for _, text := range []string{"plain", "{not json}", `"quoted"`, "  ", "[NaN]", "12", "", "{", "[1] [2]", "{}{}", "[1,]", "['a']"} {
		given := yamltext.Ordered{{Key: "a", Value: text}}
		expanded, count := Expand(given)
		if count != 0 || typed(expanded) != typed(given) {
			t.Errorf("%q: unpacked %d time(s) to %s", text, count, typed(expanded))
		}
	}
}

func TestExpandTakesWhiteSpaceAroundAsPythonStripsIt(t *testing.T) {
	expanded, count := Expand([]any{"\u00a0\x1f [1.0, -0] \u2028\n", " {} "})
	if got := typed(expanded); count != 2 || got != "[[f1.0,i0],{}]" {
		t.Errorf("unpacked %d, got %s", count, got)
	}
}

func TestExpandLeavesWhatIsNotTextOrAListOrAnObjectAsItIs(t *testing.T) {
	for _, held := range []any{nil, true, 1.5, 12} {
		if expanded, count := Expand(held); expanded != held || count != 0 {
			t.Errorf("%v became %v", held, expanded)
		}
	}
	expanded, count := Expand(map[string]any{"a": "[1]", "b": "x"})
	object, _ := expanded.(map[string]any)
	if count != 1 || typed(object["a"]) != "[i1]" || object["b"] != "x" {
		t.Errorf("unpacked %d, got %v", count, expanded)
	}
}

// Python's json does not read a whole number of more than 4300 digits, so expand leaves
// a string holding one as it is.
func TestExpandLeavesAStringHoldingANumberPythonCannotRead(t *testing.T) {
	readable := "[" + strings.Repeat("1", 4300) + "]"
	if _, count := Expand(readable); count != 1 {
		t.Error("4300 digits are read")
	}
	for _, long := range []string{"[" + strings.Repeat("1", 4301) + "]", "[-" + strings.Repeat("1", 4301) + "]"} {
		if expanded, count := Expand(long); expanded != long || count != 0 {
			t.Error("4301 digits are not")
		}
	}
	if _, count := Expand("[" + strings.Repeat("1", 5000) + ".5]"); count != 1 {
		t.Error("a float of any length is read")
	}
}

package jsontext

import (
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
)

// at is the line and column places has path at, or zeros when it has not got it.
func at(places *Places, path value.Path, key bool, document int) [2]int {
	line, column, found := places.At(path, key, document)
	if !found {
		return [2]int{}
	}
	return [2]int{line, column}
}

func TestPlacesFindsEachKeyAndValueByItsPath(t *testing.T) {
	places, err := NewPlaces(BOM + "{\n  \"a\": [1, {\"b\": true}]\n}\n{\"c\": 2}")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path     value.Path
		key      bool
		document int
		want     [2]int
	}{
		{value.Path{}, false, 0, [2]int{1, 1}},
		{nil, false, 0, [2]int{1, 1}},
		{value.Path{"a"}, false, 0, [2]int{2, 8}},
		{value.Path{"a"}, true, 0, [2]int{2, 3}},
		{value.Path{"a", 1}, false, 0, [2]int{2, 12}},
		{value.Path{"a", 1}, true, 0, [2]int{2, 12}},
		{value.Path{"a", 1, "b"}, false, 0, [2]int{2, 18}},
		{value.Path{"c"}, false, 1, [2]int{4, 7}},
		{value.Path{"c"}, true, 1, [2]int{4, 2}},
		{value.Path{}, true, 1, [2]int{4, 1}},
	}
	for _, found := range cases {
		if got := at(places, found.path, found.key, found.document); got != found.want {
			t.Errorf("%v in document %d (key %v): got %v, want %v", found.path, found.document, found.key, got, found.want)
		}
	}
	for _, missing := range []value.Path{{"missing"}, {"a", 2}, {"a", "1"}, {"c"}, {0}} {
		if _, _, found := places.At(missing, false, 0); found {
			t.Errorf("%v is not in the first document", missing)
		}
	}
	if _, _, found := places.At(value.Path{}, false, 2); found {
		t.Error("there is no third document")
	}
}

// A key given twice is placed where it was given last, as the value read is the last.
func TestAKeyGivenTwiceIsPlacedWhereItWasGivenLast(t *testing.T) {
	places, err := NewPlaces(`{"a": 1, "a": [2]}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := at(places, value.Path{"a"}, true, 0); got != [2]int{1, 10} {
		t.Errorf("got %v", got)
	}
	if got := at(places, value.Path{"a", 0}, false, 0); got != [2]int{1, 16} {
		t.Errorf("got %v", got)
	}
}

func TestPlacesAreInCharacters(t *testing.T) {
	places, err := NewPlaces("{\"\U0001f600\u00e9\": [\"\u00e9\u00e9\", {\"\u4e2d\": 1}]}")
	if err != nil {
		t.Fatal(err)
	}
	if got := at(places, value.Path{"\U0001f600\u00e9", 1, "\u4e2d"}, false, 0); got != [2]int{1, 21} {
		t.Errorf("got %v", got)
	}
}

// The Python raises ValueError where a key cannot be read as JSON, which is how a caller
// learns the text is not JSON, and an IndexError it does not mean to where a bracket
// closes nothing: both are an input error here.
func TestPlacesRefusesTextWhoseKeysAreNotJSON(t *testing.T) {
	cases := map[string]string{
		"{a: 1}":                                 "not JSON: Expecting value at line 1, column 2",
		"{\n  'a': 1}":                           "not JSON: Expecting value at line 2, column 3",
		`{"a": 1, "b\qc": 2}`:                    `not JSON: Invalid \escape at line 1, column 12`,
		"{/* why */ \"a\": 1}":                   "not JSON: Expecting value at line 1, column 2",
		"{nullx: 1}":                             "not JSON: Extra data at line 1, column 6",
		"[1]]":                                   "not JSON: nothing is open for this to close at line 1, column 4",
		"}":                                      "not JSON: nothing is open for this to close at line 1, column 1",
		"{" + strings.Repeat("1", 4301) + ": 1}": "not JSON: A whole number of more than 4300 digits at line 1, column 2",
	}
	for text, want := range cases {
		places, err := NewPlaces(text)
		if places != nil || !errs.Is(err, errs.Input) || err.Error() != want {
			t.Errorf("%.20q: got %v, want %s", text, err, want)
		}
	}
}

// Text that is not JSON can have a key that is not text. The Python keys its places by
// tuples, in which true is 1 and 2.0 is 2, so a path finds those as numbers; null is no
// key at all, and no path names any other.
func TestKeysThatAreNotTextAreFoundAsPythonFindsThem(t *testing.T) {
	places, err := NewPlaces(`{1: "a", true: "b", 2.0: ["c"], 2.5: {"d": 1}, NaN: 1, 99999999999999999999: 1, 1e300: 1, null: "e", "f": 2}`)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path value.Path
		want [2]int
	}{
		{value.Path{1}, [2]int{1, 16}}, // true is 1 too, and was given last
		{value.Path{2}, [2]int{1, 26}},
		{value.Path{2, 0}, [2]int{1, 27}},
		{value.Path{"e"}, [2]int{1, 102}}, // null was no key, so "e" was taken for one
		{value.Path{"2.5"}, [2]int{}},
		{value.Path{"2.5", "d"}, [2]int{}},
		{value.Path{"NaN"}, [2]int{}},
		{value.Path{"f"}, [2]int{}},
	}
	for _, found := range cases {
		if got := at(places, found.path, false, 0); got != found.want {
			t.Errorf("%v: got %v, want %v", found.path, got, found.want)
		}
	}
	if len(places.found) != 5 {
		t.Errorf("%d places can be named, want 5", len(places.found))
	}
}

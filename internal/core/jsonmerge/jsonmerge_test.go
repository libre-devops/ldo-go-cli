package jsonmerge

import (
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// document is JSON read into the shape every document has.
func document(t *testing.T, text string) any {
	t.Helper()
	decoded, err := yamltext.Decode([]byte(text), true)
	if err != nil {
		t.Fatalf("%s is not JSON: %v", text, err)
	}
	return value.Normal(decoded)
}

// documents is a JSON list read as the documents to merge.
func documents(t *testing.T, text string) []any {
	t.Helper()
	return document(t, text).([]any)
}

func lists(t *testing.T, text string) Lists {
	t.Helper()
	parsed, err := ParseLists(text)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func merged(t *testing.T, given []any, options Options) Merged {
	t.Helper()
	found, err := Merge(given, options)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// strictError is the StrictMergeError err is, which must be an Input error too.
func strictError(t *testing.T, err error) *StrictMergeError {
	t.Helper()
	var strict *StrictMergeError
	if !errors.As(err, &strict) {
		t.Fatalf("got %v, want a strict merge error", err)
	}
	if !errs.Is(err, errs.Input) || errs.As(err) == nil || errs.As(err).Message != err.Error() {
		t.Fatalf("%v is not an input error", err)
	}
	return strict
}

// written is a change as text, so that two can be compared: a path, a kind, the values
// (a whole number told from a float, keys in order) and the document.
func written(changes []Change) string {
	found := make([]any, len(changes))
	for index, change := range changes {
		found[index] = yamltext.Ordered{
			{Key: "path", Value: change.Path}, {Key: "kind", Value: change.Kind},
			{Key: "before", Value: change.Before}, {Key: "after", Value: change.After},
			{Key: "document", Value: change.Document},
		}
	}
	return sharedcases.TypedShape(found)
}

func TestTheDocumentsGivenAreNotChanged(t *testing.T) {
	given := documents(t, `[
		{"a": {"b": 1, "l": [{"k": 1, "v": 1}]}, "z": 0},
		{"a": {"b": null, "l": [{"k": 1, "v": 2}]}, "z": null, "n": {"x": null}}
	]`)
	before := sharedcases.TypedShape(given)
	merged(t, given, Options{Lists: lists(t, "by-key=k")})
	merged(t, given, Options{Patch: true})
	if got := sharedcases.TypedShape(given); got != before {
		t.Errorf("got %s, want %s", got, before)
	}
}

func TestAnEqualValueKeepsTheBaseSpellingOfIt(t *testing.T) {
	found := merged(t, documents(t, `[{"a": 1}, {"a": 1.0}]`), Options{})
	if held, _ := value.At(found.Document, value.Path{"a"}); !value.IsWhole(held) {
		t.Errorf("got %v (%T), want the whole number", held, held)
	}
	found = merged(t, documents(t, `[{"a": [1, 2]}, {"a": [1.0, 2.0]}]`), Options{})
	if got, want := sharedcases.TypedShape(found.Document), sharedcases.TypedShape(document(t, `{"a": [1, 2]}`)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestListModesAsTyped(t *testing.T) {
	name, id := "name", "@id"
	cases := []struct {
		text string
		mode string
		key  *string
	}{
		{"replace", "replace", nil}, {"append", "append", nil}, {"unique", "unique", nil},
		{"by-key=name", "by-key", &name}, {"by-key=@id", "by-key", &id},
	}
	for _, item := range cases {
		t.Run(item.text, func(t *testing.T) {
			want, err := NewLists(item.mode, item.key)
			if err != nil {
				t.Fatal(err)
			}
			got := lists(t, item.text)
			if got != want || got.Mode() != item.mode {
				t.Errorf("got %v, want %v", got, want)
			}
			key, keyed := got.Key()
			if keyed != (item.key != nil) || (keyed && key != *item.key) {
				t.Errorf("the key is %q (%v)", key, keyed)
			}
		})
	}
	if lists(t, "replace") != (Lists{}) || (Lists{}).Mode() != "replace" {
		t.Error("replacing is the default")
	}
	if strings.Join(ListModes, ",") != strings.Join(modeNames[:], ",") {
		t.Error("the modes named are not the modes there are")
	}
}

func TestListModesThatAreNot(t *testing.T) {
	for _, text := range []string{"", "append=x", "by-key=a.b", "by-key=a b", "by-key=x\n", "by"} {
		t.Run(text, func(t *testing.T) {
			_, err := ParseLists(text)
			if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "cannot merge lists by") {
				t.Fatalf("got %v, want an input error", err)
			}
			if !strings.Contains(errs.HintOf(err), "by-key=FIELD") {
				t.Error(errs.HintOf(err))
			}
		})
	}
}

func TestAListModeBuiltByHandWronglyIsTheCallersMistake(t *testing.T) {
	x := "x"
	cases := []struct {
		mode    string
		key     *string
		message string
	}{
		{"sideways", nil, "no list mode 'sideways' with key None: see Lists.parse"},
		{"by-key", nil, "no list mode 'by-key' with key None: see Lists.parse"},
		{"append", &x, "no list mode 'append' with key 'x': see Lists.parse"},
	}
	for _, item := range cases {
		t.Run(item.mode, func(t *testing.T) {
			_, err := NewLists(item.mode, item.key)
			if err == nil || err.Error() != item.message {
				t.Fatalf("got %v, want %s", err, item.message)
			}
			if errs.As(err) != nil {
				t.Error("the caller's mistake is not an error for the person")
			}
		})
	}
}

func TestStrictSaysWhichKeysAndWhichDocuments(t *testing.T) {
	_, err := Merge(documents(t, `[{"frequency": 1}, {"frequncy": 2}, {"x": {"y": 1}}]`), Options{Strict: true})
	strict := strictError(t, err)
	if want := "2 key(s) the documents before had not got: frequncy (document 2), x (document 3)"; err.Error() != want {
		t.Errorf("got %q, want %q", err.Error(), want)
	}
	if !strings.Contains(errs.HintOf(err), "spelling") {
		t.Error(errs.HintOf(err))
	}
	if len(strict.Unknown) != 2 || strict.Unknown[0].Kind != Added || strict.Unknown[1].Kind != Added {
		t.Error(strict.Unknown)
	}
}

func TestStrictCountsADeletionOfNothingAsUnknown(t *testing.T) {
	_, err := Merge(documents(t, `[{"a": 1}, {"b": null}]`), Options{Patch: true, Strict: true})
	strict := strictError(t, err)
	want := []Change{{Path: "b", Kind: Removed, Before: nil, After: nil, Document: 2}}
	if written(strict.Unknown) != written(want) {
		t.Errorf("got %v, want %v", strict.Unknown, want)
	}
}

func TestWithoutStrictTheSameKeysAreChanges(t *testing.T) {
	found := merged(t, documents(t, `[{"frequency": 1}, {"frequncy": 2}]`), Options{})
	if got, want := sharedcases.TypedShape(found.Document), sharedcases.TypedShape(document(t, `{"frequency": 1, "frequncy": 2}`)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	want := []Change{{Path: "frequncy", Kind: Added, Before: nil, After: value.Whole(2), Document: 2}}
	if written(found.Changes) != written(want) {
		t.Errorf("got %v, want %v", found.Changes, want)
	}
}

func TestAListAtTheTopMergesByKey(t *testing.T) {
	found := merged(t, documents(t, `[[{"n": 1}], [{"n": 1, "v": 2}, {"n": 3}]]`), Options{Lists: lists(t, "by-key=n")})
	if got, want := sharedcases.TypedShape(found.Document), sharedcases.TypedShape(document(t, `[{"n": 1, "v": 2}, {"n": 3}]`)); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if len(found.Changes) != 2 || found.Changes[0].Path != "[0].v" || found.Changes[1].Path != "[1]" {
		t.Error(found.Changes)
	}
}

func TestSameIsJSONEquality(t *testing.T) {
	cases := []struct {
		left, right string
		equal       bool
	}{
		{`1`, `1.0`, true},
		{`true`, `1`, false},
		{`false`, `0`, false},
		{`null`, `null`, true},
		{`"1"`, `1`, false},
		{`{"a": 1, "b": 2}`, `{"b": 2, "a": 1}`, true},
		{`{"a": 1}`, `{"a": 1, "b": 2}`, false},
		{`[1, 2]`, `[2, 1]`, false},
		{`[1, [2.0]]`, `[1.0, [2]]`, true},
		{`[1]`, `{"0": 1}`, false},
	}
	for _, item := range cases {
		t.Run(item.left+" and "+item.right, func(t *testing.T) {
			left, right := document(t, item.left), document(t, item.right)
			if Same(left, right) != item.equal || Same(right, left) != item.equal {
				t.Errorf("got %v and %v, want %v", Same(left, right), Same(right, left), item.equal)
			}
		})
	}
}

func TestThePackageSaysWhereItsContractIs(t *testing.T) {
	source, err := os.ReadFile("jsonmerge.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(source), "sharedcases' merge.json") {
		t.Error("the package's comment does not name the shared cases")
	}
}

// What the Python's tests do not hold, and a port can get wrong.

func TestNumbersAreComparedAsPythonComparesThem(t *testing.T) {
	huge := document(t, "1"+strings.Repeat("0", 400))
	cases := []struct {
		left, right any
		equal       bool
	}{
		{document(t, "9007199254740993"), 9007199254740992.0, false},
		{document(t, "9007199254740992"), 9007199254740992.0, true},
		{huge, math.Inf(1), false},
		{huge, huge, true},
		{huge, document(t, "1"+strings.Repeat("0", 399)), false},
		{math.Inf(1), math.Inf(1), true},
		{math.Inf(1), math.Inf(-1), false},
		{math.NaN(), math.NaN(), false},
		{value.Whole(0), math.NaN(), false},
		{value.Whole(0), math.Copysign(0, -1), true},
		{value.Whole(1), 1.5, false},
		{value.Whole(-3), -3.0, true},
		{1e25, document(t, "10000000000000000905969664"), true},
		{1e25, document(t, "10000000000000000000000000"), false},
		{0.1, 0.1, true},
		{[]any{math.NaN()}, []any{math.NaN()}, false},
	}
	for _, item := range cases {
		if Same(item.left, item.right) != item.equal || Same(item.right, item.left) != item.equal {
			t.Errorf("%v and %v: want %v", item.left, item.right, item.equal)
		}
	}
}

func TestWhatADocumentCannotHoldIsTheSameOnlyAsWhatEqualsIt(t *testing.T) {
	if !Same(struct{ A int }{1}, struct{ A int }{1}) || Same(struct{ A int }{1}, struct{ A int }{2}) {
		t.Error("two values that are no JSON are compared as they are")
	}
	if Same(struct{}{}, yamltext.Ordered{}) || Same(yamltext.Ordered{}, struct{}{}) {
		t.Error("an object is not what is no object")
	}
}

func TestNaNIsAChangeEvenToItself(t *testing.T) {
	base := yamltext.Ordered{{Key: "a", Value: math.NaN()}}
	found := merged(t, []any{base, yamltext.Ordered{{Key: "a", Value: math.NaN()}}}, Options{})
	if len(found.Changes) != 1 || found.Changes[0].Kind != Changed || found.Changes[0].Path != "a" {
		t.Error(found.Changes)
	}
}

func TestOneDocumentIsItself(t *testing.T) {
	base := document(t, `{"a": [1]}`)
	found := merged(t, []any{base}, Options{Strict: true})
	if sharedcases.TypedShape(found.Document) != sharedcases.TypedShape(base) || found.Changes == nil || len(found.Changes) != 0 {
		t.Error(found)
	}
}

// A slice with room after its last item is written into by append, where Python makes a
// list of its own: nothing a merge adds may land in a document given.
func TestRoomInADocumentGivenIsNotWrittenInto(t *testing.T) {
	for _, mode := range []string{"replace", "append", "unique", "by-key=k"} {
		t.Run(mode, func(t *testing.T) {
			base, held := withRoom(t)
			overlay := document(t, `{"l": [{"k": 1, "new": true}, {"k": 2}, 7], "o": {"y": 2}, "z": 3}`)
			before := sharedcases.TypedShape([]any{base, overlay})
			found := merged(t, []any{base, overlay}, Options{Lists: lists(t, mode)})
			again := merged(t, []any{found.Document, overlay, overlay}, Options{Lists: lists(t, mode)})
			if got := sharedcases.TypedShape([]any{base, overlay}); got != before {
				t.Errorf("the documents given are now %s, were %s", got, before)
			}
			held.check(t)
			if mode == "append" && len(again.Changes) != 2 {
				t.Error(again.Changes)
			}
		})
	}
	t.Run("patch", func(t *testing.T) {
		base, held := withRoom(t)
		overlay := document(t, `{"l": null, "o": {"x": null, "y": {"n": null}}, "z": 3, "gone": null}`)
		before := sharedcases.TypedShape([]any{base, overlay})
		found := merged(t, []any{base, overlay, overlay}, Options{Patch: true})
		if got := sharedcases.TypedShape([]any{base, overlay}); got != before {
			t.Errorf("the documents given are now %s, were %s", got, before)
		}
		held.check(t)
		if got, want := sharedcases.TypedShape(found.Document), sharedcases.TypedShape(document(t, `{"o": {"y": {}}, "z": 3}`)); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	})
}

// room is the room past the end of a document's object and its list, which must stay as
// it was.
type room struct {
	object yamltext.Ordered
	list   []any
}

// withRoom is a base document whose object, and the list and object inside it, each have
// room for more, marked so that a write into it shows.
func withRoom(t *testing.T) (any, room) {
	t.Helper()
	list := make([]any, 1, 8)
	list[0] = document(t, `{"k": 1}`)
	inner := make(yamltext.Ordered, 1, 8)
	inner[0] = yamltext.Pair{Key: "x", Value: value.Whole(1)}
	base := make(yamltext.Ordered, 2, 8)
	base[0] = yamltext.Pair{Key: "l", Value: list}
	base[1] = yamltext.Pair{Key: "o", Value: inner}
	held := room{object: base[:8], list: list[:8]}
	for index := 2; index < 8; index++ {
		held.object[index] = yamltext.Pair{Key: "untouched"}
	}
	for index := 1; index < 8; index++ {
		held.list[index] = "untouched"
	}
	return base, held
}

func (r room) check(t *testing.T) {
	t.Helper()
	for index := 2; index < 8; index++ {
		if r.object[index].Key != "untouched" {
			t.Errorf("the room after the base's keys holds %v", r.object[index])
		}
	}
	for index := 1; index < 8; index++ {
		if r.list[index] != "untouched" {
			t.Errorf("the room after the base's items holds %v", r.list[index])
		}
	}
}

func TestAMessageIsNotAFormat(t *testing.T) {
	_, err := Merge(documents(t, `[{}, {"100%s": 1, "%d": {"%v": 2}}]`), Options{Strict: true})
	if err == nil || err.Error() != "2 key(s) the documents before had not got: 100%s (document 2), %d (document 2)" {
		t.Error(err)
	}
	_, err = ParseLists("%s=%d")
	if err == nil || err.Error() != "cannot merge lists by '%s=%d'" {
		t.Error(err)
	}
}

func TestAListModeIsQuotedAsPythonQuotesIt(t *testing.T) {
	cases := []struct{ text, message string }{
		{"by-key=a'b", `cannot merge lists by "by-key=a'b"`},
		{"by-key=a'b\"c", `cannot merge lists by 'by-key=a\'b"c'`},
		{"by-key=a\U000000a0b", "cannot merge lists by 'by-key=a\\xa0b'"},
		{"by-key=\U0000200b\U00002028", "cannot merge lists by 'by-key=\\u200b\\u2028'"},
		{"x\U000e0001", "cannot merge lists by 'x\\U000e0001'"},
		{"by-key=x\n", `cannot merge lists by 'by-key=x\n'`},
		{"é", "cannot merge lists by 'é'"},
	}
	for _, item := range cases {
		_, err := ParseLists(item.text)
		if err == nil || err.Error() != item.message {
			t.Errorf("%q: got %v, want %s", item.text, err, item.message)
		}
	}
	// A zero-width space is no white space, so it can be a field, as it can in Python.
	if key, keyed := lists(t, "by-key=\U0000200b").Key(); !keyed || key != "\U0000200b" {
		t.Errorf("the key is %q", key)
	}
	key := "it's"
	if _, err := NewLists("a\tb", &key); err == nil || err.Error() != `no list mode 'a\tb' with key "it's": see Lists.parse` {
		t.Error(err)
	}
	empty := ""
	if found, err := NewLists("by-key", &empty); err != nil || found.Mode() != "by-key" {
		t.Error("an empty key is a key, as it is in Python")
	}
	for _, text := range []string{"append=", "replace=", "unique="} {
		if found := lists(t, text); found.Mode() != strings.TrimSuffix(text, "=") {
			t.Errorf("%s: %v", text, found)
		}
	}
}

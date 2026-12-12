package jsonpatch

import (
	"math"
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

// held is what a shared case holds under key, in the shape every document has.
func held(item yamltext.Ordered, key string) any {
	found, _ := item.Get(key)
	return value.Normal(found)
}

// The shared cases are the contract the Python ldo and LibreDevOpsHelpers meet too.
func TestEachSharedCase(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "json-patch") {
		if !item.Has("result") {
			continue
		}
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			changed, err := Apply(held(item, "document"), held(item, "patch"))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := sharedcases.Shape(changed), sharedcases.Shape(held(item, "result")); got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		})
	}
}

func TestEachSharedRefusal(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "json-patch") {
		if !item.Has("refused") {
			continue
		}
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			changed, err := Apply(held(item, "document"), held(item, "patch"))
			if !errs.Is(err, errs.Input) || changed != nil {
				t.Fatalf("got %v and %v, want an input error", changed, err)
			}
			if err.Error() != sharedcases.Text(item, "refused") {
				t.Errorf("got %q, want %q", err.Error(), sharedcases.Text(item, "refused"))
			}
			if got := errs.HintOf(err); got != sharedcases.Text(item, "hint") {
				t.Errorf("the hint is %q, want %q", got, sharedcases.Text(item, "hint"))
			}
		})
	}
}

func TestTheDocumentGivenIsLeftAsItWas(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "json-patch") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			if item.Has("result") == item.Has("refused") {
				t.Fatal("a case has a result or a refusal, and not both")
			}
			given, patch := held(item, "document"), held(item, "patch")
			before := sharedcases.TypedShape([]any{given, patch})
			_, _ = Apply(given, patch)
			if got := sharedcases.TypedShape([]any{given, patch}); got != before {
				t.Errorf("the document and the patch are now %s, were %s", got, before)
			}
		})
	}
}

func TestATestTellsTrueFromOneAndAListFromALongerOne(t *testing.T) {
	given := document(t, `{"flag": true, "items": [1, 2]}`)
	cases := []struct{ path, value string }{{"/flag", `1`}, {"/items", `[1, 2, 3]`}, {"/items", `{"0": 1}`}}
	for _, item := range cases {
		t.Run(item.path+" is "+item.value, func(t *testing.T) {
			patch := document(t, `[{"op": "test", "path": "`+item.path+`", "value": `+item.value+`}]`)
			_, err := Apply(given, patch)
			if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "does not hold the value tested") {
				t.Fatal(err)
			}
		})
	}
}

// What the Python's tests do not hold, and a port can get wrong.

// applied is the document a patch makes of one, both given as JSON.
func applied(t *testing.T, given, patch string) any {
	t.Helper()
	changed, err := Apply(document(t, given), document(t, patch))
	if err != nil {
		t.Fatal(err)
	}
	return changed
}

func same(t *testing.T, got any, want string) {
	t.Helper()
	if found, wanted := sharedcases.TypedShape(got), sharedcases.TypedShape(document(t, want)); found != wanted {
		t.Errorf("got %s, want %s", found, wanted)
	}
}

func TestAKeyMovedOntoItselfGoesLast(t *testing.T) {
	changed := applied(t, `{"a": 1, "b": 2, "c": 3}`, `[{"op": "move", "from": "/a", "path": "/a"}]`)
	same(t, changed, `{"b": 2, "c": 3, "a": 1}`)
	changed = applied(t, `{"a": 1, "b": 2, "c": 3}`, `[{"op": "add", "path": "/a", "value": 9}, {"op": "replace", "path": "/b", "value": 8}]`)
	same(t, changed, `{"a": 9, "b": 8, "c": 3}`)
}

func TestTheResultIsNotThePatchsOrTheDocuments(t *testing.T) {
	given := document(t, `{"keep": {"x": [1]}, "tags": ["a"]}`)
	patch := document(t, `[
		{"op": "add", "path": "/new", "value": {"x": [1]}},
		{"op": "add", "path": "/new/x/-", "value": 2},
		{"op": "add", "path": "/new/y", "value": 3},
		{"op": "replace", "path": "/tags", "value": [{"k": 1}]},
		{"op": "add", "path": "/tags/0/z", "value": 4},
		{"op": "copy", "from": "/keep", "path": "/kept"},
		{"op": "add", "path": "/kept/x/-", "value": 5},
		{"op": "add", "path": "", "value": {"all": {"new": []}}},
		{"op": "add", "path": "/all/new/-", "value": 6},
		{"op": "replace", "path": "", "value": {"again": {}}},
		{"op": "add", "path": "/again/more", "value": 7}
	]`)
	before := sharedcases.TypedShape([]any{given, patch})
	changed, err := Apply(given, patch)
	if err != nil {
		t.Fatal(err)
	}
	same(t, changed, `{"again": {"more": 7}}`)
	if got := sharedcases.TypedShape([]any{given, patch}); got != before {
		t.Errorf("the document and the patch are now %s, were %s", got, before)
	}

	// Nor does changing the result afterwards reach them.
	result, err := Apply(given, document(t, `[{"op": "add", "path": "/new", "value": {"x": [1]}}]`))
	if err != nil {
		t.Fatal(err)
	}
	result.(yamltext.Ordered)[0].Value.(yamltext.Ordered)[0].Value.([]any)[0] = "changed"
	if got := sharedcases.TypedShape([]any{given, patch}); got != before {
		t.Errorf("the document and the patch are now %s, were %s", got, before)
	}
}

func TestARefusedPatchChangesNothing(t *testing.T) {
	given := document(t, `{"name": "rule", "tags": ["a", "b"], "alert": {"severity": "low"}}`)
	before := sharedcases.TypedShape(given)
	cases := []struct{ patch, message string }{
		{
			`[{"op": "remove", "path": "/name"}, {"op": "add", "path": "/tags/-", "value": "c"}, {"op": "test", "path": "/tags/2", "value": "x"}]`,
			"cannot apply change 3 of the patch: /tags/2 does not hold the value tested",
		},
		{
			`[{"op": "move", "from": "/alert/severity", "path": "/nope/x"}]`,
			"cannot apply change 1 of the patch: /nope names nothing in the document",
		},
		{
			`[{"op": "add", "path": "", "value": [1]}, {"op": "remove", "path": "/1"}]`,
			"cannot apply change 2 of the patch: /1 names no item of the list there",
		},
		{
			`[{"op": "replace", "path": "/tags/0", "value": "z"}, {"op": "copy", "from": "/tags/9", "path": "/x"}]`,
			"cannot apply change 2 of the patch: /tags/9 names no item of the list there",
		},
	}
	for _, item := range cases {
		changed, err := Apply(given, document(t, item.patch))
		if !errs.Is(err, errs.Input) || changed != nil || err.Error() != item.message {
			t.Errorf("got %v and %v, want %s", changed, err, item.message)
		}
		if got := sharedcases.TypedShape(given); got != before {
			t.Errorf("the document is now %s, was %s", got, before)
		}
	}
}

func TestPointersAsRFC6901WritesThem(t *testing.T) {
	given := `{"a/b": 1, "m~n": 2, "~1": 3, "": {"": 4}, "é": [10, 20], "x": {"0": "key"}}`
	changed := applied(t, given, `[
		{"op": "test", "path": "/a~1b", "value": 1},
		{"op": "test", "path": "/m~0n", "value": 2},
		{"op": "test", "path": "/~01", "value": 3},
		{"op": "test", "path": "//", "value": 4},
		{"op": "test", "path": "/é/1", "value": 20},
		{"op": "test", "path": "/x/0", "value": "key"},
		{"op": "add", "path": "/~0~1", "value": 5},
		{"op": "remove", "path": "/"}
	]`)
	same(t, changed, `{"a/b": 1, "m~n": 2, "~1": 3, "é": [10, 20], "x": {"0": "key"}, "~/": 5}`)

	refused := []struct{ patch, message string }{
		{`[{"op": "remove", "path": "/~0~1/x"}]`, "cannot apply change 1 of the patch: /~0~1 names nothing in the document"},
		{`[{"op": "add", "path": "/a~1b/c", "value": 1}]`, "cannot apply change 1 of the patch: /a~1b is not a map or a list"},
		{`[{"op": "add", "path": "/~", "value": 1}]`, "cannot apply change 1 of the patch: its path /~ has a ~ that is not ~0 or ~1"},
		{`[{"op": "add", "path": "/a~", "value": 1}]`, "cannot apply change 1 of the patch: its path /a~ has a ~ that is not ~0 or ~1"},
		{`[{"op": "add", "path": "/~~0", "value": 1}]`, "cannot apply change 1 of the patch: its path /~~0 has a ~ that is not ~0 or ~1"},
		{`[{"op": "move", "path": "/a", "from": "x~1"}]`, "cannot apply change 1 of the patch: its from x~1 is not a JSON Pointer: it must start with /"},
		{`[{"op": "move", "path": "/a", "from": "/~2"}]`, "cannot apply change 1 of the patch: its from /~2 has a ~ that is not ~0 or ~1"},
		{`[{"op": "copy", "path": 1, "from": "/a"}]`, "cannot apply change 1 of the patch: it has no path, a JSON Pointer such as /a/0"},
		{`[{"op": "copy", "path": "/a", "from": null}]`, "cannot apply change 1 of the patch: it has no from, a JSON Pointer such as /a/0"},
		{`[{"op": "replace", "path": "/é/2", "value": 1}]`, "cannot apply change 1 of the patch: /é/2 names no item of the list there"},
		{`[{"op": "replace", "path": "/é/-", "value": 1}]`, "cannot apply change 1 of the patch: /é/- names no item of the list there"},
		{`[{"op": "replace", "path": "/nope", "value": 1}]`, "cannot apply change 1 of the patch: /nope names nothing in the document"},
		{`[{"op": "replace", "path": "/a~1b/c", "value": 1}]`, "cannot apply change 1 of the patch: /a~1b/c names nothing in the document"},
		{`[{"op": "replace", "path": "/x/0/1/2", "value": 1}]`, "cannot apply change 1 of the patch: /x/0/1 names nothing in the document"},
		{`[{"op": "remove", "path": "/é/0/0"}]`, "cannot apply change 1 of the patch: /é/0/0 names nothing in the document"},
		{`[{"op": "replace"}]`, "cannot apply change 1 of the patch: it has no path, a JSON Pointer such as /a/0"},
		{`[{"op": "replace", "path": "/x"}]`, "cannot apply change 1 of the patch: replace needs a value"},
		{`[{"op": "test", "path": "/x"}]`, "cannot apply change 1 of the patch: test needs a value"},
		{`[{"op": 1, "path": "/x"}]`, "cannot apply change 1 of the patch: its op is not one of add, remove, replace, move, copy, test"},
		{`[{"path": "/x"}]`, "cannot apply change 1 of the patch: its op is not one of add, remove, replace, move, copy, test"},
		{`[{"op": "move", "from": "", "path": ""}]`, "cannot apply change 1 of the patch: it removes the document itself"},
		{`[{"op": "move", "from": "", "path": "/x/y"}]`, "cannot apply change 1 of the patch: it moves the document into itself"},
		{`[{"op": "test", "path": "", "value": null}, {"op": "x"}]`, "cannot apply change 1 of the patch: the document does not hold the value tested"},
	}
	for _, item := range refused {
		changed, err := Apply(document(t, given), document(t, item.patch))
		if !errs.Is(err, errs.Input) || changed != nil || err.Error() != item.message {
			t.Errorf("%s: got %v and %v, want %s", item.patch, changed, err, item.message)
		}
		if errs.HintOf(err) != hint {
			t.Errorf("%s: the hint is %q", item.patch, errs.HintOf(err))
		}
	}
}

func TestAnItemsNumberIsDigitsWithNoZeroBeforeThem(t *testing.T) {
	list := `["a", "b"]`
	same(t, applied(t, list, `[{"op": "add", "path": "/2", "value": "c"}, {"op": "add", "path": "/-", "value": "d"}, {"op": "add", "path": "/0", "value": "z"}]`), `["z", "a", "b", "c", "d"]`)
	same(t, applied(t, list, `[{"op": "remove", "path": "/1"}, {"op": "replace", "path": "/0", "value": 1}]`), `[1]`)
	for _, part := range []string{"3", "01", "00", "-1", "+1", "1.0", "1e0", " 1", "1 ", "", "x", "٣", "0\n", "99999999999999999999999"} {
		patch := []any{yamltext.Ordered{{Key: "op", Value: "add"}, {Key: "path", Value: "/" + part}, {Key: "value", Value: "c"}}}
		_, err := Apply(document(t, list), patch)
		want := "cannot apply change 1 of the patch: /" + part + " names no item of the list there"
		if err == nil || err.Error() != want {
			t.Errorf("%q: got %v, want %s", part, err, want)
		}
	}
	for _, part := range []string{"2", "-", "02"} {
		patch := []any{yamltext.Ordered{{Key: "op", Value: "remove"}, {Key: "path", Value: "/" + part}}}
		if _, err := Apply(document(t, list), patch); err == nil {
			t.Errorf("%s names no item to remove", part)
		}
	}
}

func TestATestComparesNumbersAsPythonDoes(t *testing.T) {
	cases := []struct {
		held, tested any
		equal        bool
	}{
		{document(t, "1"), 1.0, true},
		{document(t, "9007199254740993"), 9007199254740992.0, false},
		{document(t, "1"+strings.Repeat("0", 400)), math.Inf(1), false},
		{math.Inf(1), math.Inf(1), true},
		{math.NaN(), math.NaN(), false},
		{document(t, "0"), false, false},
		{document(t, `{"a": [1, {"b": 2.0}]}`), document(t, `{"a": [1.0, {"b": 2}]}`), true},
	}
	for _, item := range cases {
		patch := []any{yamltext.Ordered{{Key: "op", Value: "test"}, {Key: "path", Value: "/v"}, {Key: "value", Value: item.tested}}}
		_, err := Apply(yamltext.Ordered{{Key: "v", Value: item.held}}, patch)
		if item.equal != (err == nil) {
			t.Errorf("%v tested as %v: %v", item.held, item.tested, err)
		}
	}
}

func TestAPatchThatIsNotAListOrAChangeThatIsNotAMap(t *testing.T) {
	for _, patch := range []any{nil, "x", true, value.Whole(1), yamltext.Ordered{}} {
		changed, err := Apply(document(t, `{}`), patch)
		if !errs.Is(err, errs.Input) || changed != nil || err.Error() != "cannot apply the patch: it is not a list of changes" || errs.HintOf(err) != hint {
			t.Errorf("%v: got %v and %v", patch, changed, err)
		}
	}
	for _, one := range []any{nil, "add", true, value.Whole(1), []any{}} {
		_, err := Apply(document(t, `{}`), []any{yamltext.Ordered{{Key: "op", Value: "test"}, {Key: "path", Value: ""}, {Key: "value", Value: yamltext.Ordered{}}}, one})
		if !errs.Is(err, errs.Input) || err.Error() != "cannot apply change 2 of the patch: it is not a map" {
			t.Errorf("%v: got %v", one, err)
		}
	}
	same(t, applied(t, `{"a": 1}`, `[]`), `{"a": 1}`)
}

func TestAMessageIsNotAFormat(t *testing.T) {
	_, err := Apply(document(t, `{}`), document(t, `[{"op": "remove", "path": "/%s/%d"}]`))
	if err == nil || err.Error() != "cannot apply change 1 of the patch: /%s names nothing in the document" {
		t.Error(err)
	}
	_, err = Apply(document(t, `{}`), document(t, `[{"op": "remove", "path": "%s%%"}]`))
	if err == nil || err.Error() != "cannot apply change 1 of the patch: its path %s%% is not a JSON Pointer: it must start with /" {
		t.Error(err)
	}
}

package value

import (
	"encoding/json"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

func TestEachKindIsTold(t *testing.T) {
	cases := map[string]any{
		KindNull: nil, KindBoolean: true, KindText: "x", KindList: []any{},
		KindObject: yamltext.Ordered{}, KindFloat: 1.5, KindWhole: json.Number("12"),
	}
	for want, given := range cases {
		if got := Kind(given); got != want {
			t.Errorf("%v: %s, want %s", given, got, want)
		}
	}
	if Kind(map[string]any{}) != KindObject || Kind(3) != KindWhole || Kind(int64(3)) != KindWhole {
		t.Error("a map is an object and a Go integer a whole number")
	}
	if Kind(json.Number("1.0")) != KindFloat || Kind(json.Number("1e3")) != KindFloat || Kind(struct{}{}) != "" {
		t.Error("a number with a point or an exponent is a float")
	}
	if !IsWhole(json.Number("-3")) || IsWhole(3.0) || !IsFloat(3.0) || IsFloat("3") || !IsNumber(3.0) || IsNumber(true) {
		t.Error("whole numbers, floats and numbers")
	}
}

func TestWholeNumbersOfAnySize(t *testing.T) {
	huge, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
	if FromBig(huge) != "123456789012345678901234567890" || Whole(-7) != "-7" {
		t.Error("written")
	}
	if got, ok := Big(FromBig(huge)); !ok || got.Cmp(huge) != 0 {
		t.Error(got)
	}
	if got, ok := Big(5); !ok || got.Int64() != 5 {
		t.Error(got)
	}
	if got, ok := Big(int64(6)); !ok || got.Int64() != 6 {
		t.Error(got)
	}
	for _, not := range []any{1.5, json.Number("1.0"), "1", nil, json.Number("x")} {
		if _, ok := Big(not); ok {
			t.Errorf("%v is not a whole number", not)
		}
	}
	if got, ok := Int(json.Number("42")); !ok || got != 42 {
		t.Error(got)
	}
	if _, ok := Int(FromBig(huge)); ok {
		t.Error("too big for an int")
	}
	if _, ok := Int("42"); ok {
		t.Error("text is not a number")
	}
}

func TestANumberAsAFloat(t *testing.T) {
	for given, want := range map[any]float64{1.5: 1.5, 2: 2, int64(3): 3, json.Number("4"): 4, json.Number("2.5e1"): 25} {
		if got, ok := Float(given); !ok || got != want {
			t.Errorf("%v: %v", given, got)
		}
	}
	if got, ok := Float(json.Number("1e400")); !ok || !math.IsInf(got, 1) {
		t.Error("too big is an infinity", got)
	}
	for _, not := range []any{"1", nil, true, json.Number("x")} {
		if _, ok := Float(not); ok {
			t.Errorf("%v is not a number", not)
		}
	}
}

func TestNormalGivesThePackagesShape(t *testing.T) {
	given := map[string]any{
		"z": []any{json.Number("1"), json.Number("1.0"), json.Number("-0"), json.Number("1e400"), 2, int64(3)},
		"a": yamltext.Ordered{{Key: "k", Value: []string{"x"}}},
		"n": json.Number("bad"), "f": json.Number("1e+x"),
	}
	got, _ := json.Marshal(Normal(given))
	// An infinity is not JSON, so that one is looked at on its own.
	object := Normal(given).(yamltext.Ordered)
	list, _ := object.Get("z")
	items := list.([]any)
	if !math.IsInf(items[3].(float64), 1) {
		t.Error(items[3])
	}
	if items[0] != json.Number("1") || items[1] != 1.0 || items[2] != json.Number("0") || items[4] != json.Number("2") || items[5] != json.Number("3") {
		t.Error(items)
	}
	if object.Keys()[0] != "a" || object.Keys()[3] != "z" {
		t.Error(object.Keys(), string(got))
	}
	if kept, _ := object.Get("n"); kept != json.Number("bad") {
		t.Error(kept)
	}
	if kept, _ := object.Get("f"); kept != json.Number("1e+x") {
		t.Error(kept)
	}
}

func TestSameIsWhatJSONCallsTheSame(t *testing.T) {
	same := [][2]any{
		{nil, nil}, {true, true}, {"a", "a"}, {json.Number("1"), 1.0}, {1, json.Number("1")},
		{[]any{1, "a"}, []any{1.0, "a"}},
		{yamltext.Ordered{{Key: "a", Value: 1}, {Key: "b", Value: 2}}, map[string]any{"b": 2, "a": 1}},
		{json.Number("123456789012345678901234567890"), json.Number("123456789012345678901234567890")},
		{json.Number("9007199254740992"), 9007199254740992.0}, {1e30, json.Number("1000000000000000019884624838656")},
		{math.Inf(1), math.Inf(1)}, {json.Number("0"), math.Copysign(0, -1)},
	}
	for _, pair := range same {
		if !Same(pair[0], pair[1]) {
			t.Errorf("%v and %v are the same", pair[0], pair[1])
		}
	}
	different := [][2]any{
		{nil, false}, {true, 1}, {1, true}, {"1", 1}, {true, false}, {"a", "b"}, {"a", nil},
		{[]any{1}, []any{1, 2}}, {[]any{1}, []any{2}}, {[]any{1}, "x"},
		{yamltext.Ordered{{Key: "a", Value: 1}}, yamltext.Ordered{{Key: "b", Value: 1}}},
		{yamltext.Ordered{{Key: "a", Value: 1}}, yamltext.Ordered{{Key: "a", Value: 2}}},
		{yamltext.Ordered{{Key: "a", Value: 1}}, yamltext.Ordered{}}, {yamltext.Ordered{}, []any{}},
		{math.NaN(), math.NaN()}, {1.5, 2}, {struct{}{}, struct{}{}},
		{json.Number("123456789012345678901234567890"), json.Number("123456789012345678901234567891")},
		{json.Number("9007199254740993"), 9007199254740992.0}, {9007199254740992.0, json.Number("9007199254740993")},
		{json.Number("1" + strings.Repeat("0", 400)), math.Inf(1)}, {math.Inf(-1), json.Number("-1" + strings.Repeat("0", 400))},
		{json.Number("1"), math.NaN()}, {json.Number("1"), 1.5},
	}
	for _, pair := range different {
		if Same(pair[0], pair[1]) {
			t.Errorf("%v and %v are not the same", pair[0], pair[1])
		}
	}
}

func TestAPathIsAKeyAndLeadsToAValue(t *testing.T) {
	document := yamltext.Ordered{{Key: "items", Value: []any{"a", yamltext.Ordered{{Key: "n", Value: 1}}}}}
	base := Path{"items"}
	deeper := base.With(1).With("n")
	if len(base) != 1 || len(deeper) != 3 {
		t.Error(base, deeper)
	}
	if got, ok := At(document, deeper); !ok || got != 1 {
		t.Error(got)
	}
	if got, ok := At(document, Path{"items", -2}); !ok || got != "a" {
		t.Error(got)
	}
	if got, ok := At(document, nil); !ok || got == nil {
		t.Error(got)
	}
	for _, missing := range []Path{{"none"}, {"items", 5}, {"items", -3}, {"items", "n"}, {0}, {"items", 1.5}} {
		if _, ok := At(document, missing); ok {
			t.Errorf("%v is not there", missing)
		}
	}
	// A key that looks like a number, and a number, are different steps.
	if (Path{"1"}).Key() == (Path{1}).Key() || (Path{"a", "b"}).Key() == (Path{"a/b"}).Key() || (Path{}).Key() != "" {
		t.Error("keys")
	}
}

func TestACopyIsItsOwn(t *testing.T) {
	original := yamltext.Ordered{{Key: "list", Value: []any{yamltext.Ordered{{Key: "n", Value: 1}}}}}
	copied := Copy(original).(yamltext.Ordered)
	inner := copied[0].Value.([]any)[0].(yamltext.Ordered)
	inner[0].Value = 2
	copied[0].Key = "changed"
	if original[0].Key != "list" || original[0].Value.([]any)[0].(yamltext.Ordered)[0].Value != 1 {
		t.Error(original)
	}
	if Copy("text") != "text" {
		t.Error("a scalar is itself")
	}
}

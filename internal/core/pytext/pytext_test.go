package pytext

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

func TestAValueIsWrittenAsPythonsReprWritesIt(t *testing.T) {
	for want, found := range map[string]any{
		"None": nil, "True": true, "5": json.Number("5"), "nan": math.NaN(), "inf": math.Inf(1), "False": false, "-inf": math.Inf(-1), "0.1": 0.1,
		"['a', {'k': 1.0}]": []any{"a", yamltext.Ordered{{Key: "k", Value: 1.0}}},
		"7":                 7,
	} {
		if got := Repr(found); got != want {
			t.Errorf("%v: %s, want %s", found, got, want)
		}
	}
}

// Each is what Python 3.13's str.splitlines gives.
func TestTextIsSplitAtEveryLineEndPythonKnows(t *testing.T) {
	for text, want := range map[string][]string{
		"": {}, "a": {"a"}, "a\n": {"a"}, "a\n\nb": {"a", "", "b"}, "a\r\nb\rc": {"a", "b", "c"}, "\n": {""}, "a\n\r": {"a", ""},
		"a\x1cb\u2028c\u0085d\ve": {"a", "b", "c", "d", "e"}, "a\x1fb\tc": {"a\x1fb\tc"},
	} {
		if got := Lines(text); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestACountHasItsThousandsApart(t *testing.T) {
	for count, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 20001: "20,001", 1234567: "1,234,567", -4321: "-4,321"} {
		if got := Grouped(count); got != want {
			t.Errorf("%d: %s, want %s", count, got, want)
		}
	}
}

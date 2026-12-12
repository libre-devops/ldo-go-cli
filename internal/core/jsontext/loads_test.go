package jsontext

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// testdata/loads.json is what Python's json.loads gives each text: the error's own words,
// or (for the few that are JSON) the value's repr, which the test below spells out.
func TestLoadsSaysWhatPythonsLoadsSays(t *testing.T) {
	data, err := os.ReadFile("testdata/loads.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Text  string  `json:"text"`
		Error *string `json:"error"`
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	refused := 0
	for _, test := range cases {
		_, err := Loads(test.Text)
		if test.Error == nil {
			if err != nil {
				t.Errorf("%q is JSON to Python: %v", test.Text, err)
			}
			continue
		}
		refused++
		if err == nil || err.Error() != *test.Error {
			t.Errorf("%q: %v, want %s", test.Text, err, *test.Error)
			continue
		}
		// A number too long for int() is Python's ValueError, which names no place; the
		// rest are its JSONDecodeError, which does.
		var failed *DecodeError
		if errors.As(err, &failed) == strings.HasPrefix(*test.Error, "Exceeds the limit") {
			t.Errorf("%q: %T", test.Text, err)
		}
	}
	if refused < 20 {
		t.Errorf("only %d refused texts were compared", refused)
	}
}

func TestLoadsGivesTheValuePythonHolds(t *testing.T) {
	read, err := Loads(`{"a": 1, "b": [1.0, 1e2, -0, 1.50, 123456789012345678901234567890, NaN, -Infinity], "a": 3}`)
	if err != nil {
		t.Fatal(err)
	}
	object, ok := read.(yamltext.Ordered)
	if !ok || len(object) != 2 || object[0].Key != "a" || object[0].Value != json.Number("3") {
		t.Fatalf("a key given twice stays first and holds the last value: %#v", read)
	}
	items := object[1].Value.([]any)
	if items[0] != 1.0 || items[1] != 100.0 || items[2] != json.Number("0") || items[3] != 1.5 {
		t.Errorf("numbers: %#v", items[:4])
	}
	if items[4] != json.Number("123456789012345678901234567890") {
		t.Errorf("a big whole number: %#v", items[4])
	}
	if float, ok := items[5].(float64); !ok || !math.IsNaN(float) {
		t.Errorf("NaN: %#v", items[5])
	}
	if items[6] != math.Inf(-1) {
		t.Errorf("-Infinity: %#v", items[6])
	}
}

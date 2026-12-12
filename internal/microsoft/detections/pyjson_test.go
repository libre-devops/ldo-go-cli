package detections

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// What is read is Python's json.loads, written as Python's repr writes it. The files of
// testdata/tables-read.json hold many more, with the words for each that is not JSON.
func TestJSONIsReadAsPythonReadsIt(t *testing.T) {
	for text, want := range map[string]string{
		`{"b": [1, -0, 1.5, 1e3, -0.0, 1e16, 1e-7], "a": {"k": null}, "t": true, "f": false}`: "{'b': [1, 0, 1.5, 1000.0, -0.0, 1e+16, 1e-07], 'a': {'k': None}, 't': True, 'f': False}",
		`{"a": 1, "b": 2, "a": 3}`:                "{'a': 3, 'b': 2}",
		"[NaN, Infinity, -Infinity, 1e999]":       "[nan, inf, -inf, inf]",
		`"\u00E9\u00e9\uD83D\uDE00"`:              `'\u00e9\u00e9\U0001F600'`,
		" \t\r\n[ ]\n":                            "[]",
		"{ }":                                     "{}",
		`"\u00e9\ud83d\ude00\/\b\f\n\r\t\"\\"`:    `'\u00e9\U0001F600/\x08\x0c\n\r\t"\\'`,
		`["it's", "say \"hi\"", "it's \"both\""]`: `["it's", 'say "hi"', 'it\'s "both"']`,
		"123456789012345678901234567890":          "123456789012345678901234567890",
		`"\u00a0\u2028\u00ad\udbff\udfff\u007f"`:  `'\xa0\u2028\xad\U0010ffff\x7f'`,
		strings.Repeat("9", 4300):                 strings.Repeat("9", 4300),
	} {
		found, err := loadJSON(text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		if got := pythonRepr(found); got != strings.NewReplacer(`\u00e9`, "\u00e9", `\U0001F600`, "\U0001F600").Replace(want) {
			t.Errorf("%q:\n got %s\nwant %s", text, got, want)
		}
	}
}

func TestTextThatIsNotJSONIsRefusedInPythonsWords(t *testing.T) {
	for text, want := range map[string]string{
		"":                              "Expecting value: line 1 column 1 (char 0)",
		"\ufeff{}":                      "Unexpected UTF-8 BOM (decode using utf-8-sig): line 1 column 1 (char 0)",
		"[1,\n \u00e9\u00e9 x]":         "Expecting value: line 2 column 2 (char 5)",
		"[\n\n  \"\U0001F600\",\n  ]":   "Illegal trailing comma before end of array: line 3 column 6 (char 8)",
		`{"a":1,}`:                      "Illegal trailing comma before end of object: line 1 column 7 (char 6)",
		`{"a" 1}`:                       "Expecting ':' delimiter: line 1 column 6 (char 5)",
		`{"a":1 "b":2}`:                 "Expecting ',' delimiter: line 1 column 8 (char 7)",
		"[1 2]":                         "Expecting ',' delimiter: line 1 column 4 (char 3)",
		"{a:1}":                         "Expecting property name enclosed in double quotes: line 1 column 2 (char 1)",
		`{"a":1} x`:                     "Extra data: line 1 column 9 (char 8)",
		`{"ab`:                          "Unterminated string starting at: line 1 column 2 (char 1)",
		`"abc`:                          "Unterminated string starting at: line 1 column 1 (char 0)",
		`"abc\`:                         "Unterminated string starting at: line 1 column 1 (char 0)",
		`["\u1234`:                      "Unterminated string starting at: line 1 column 2 (char 1)",
		`"a\x"`:                         `Invalid \escape: line 1 column 3 (char 2)`,
		`"a\u12G4"`:                     `Invalid \uXXXX escape: line 1 column 4 (char 3)`,
		`"\u`:                           `Invalid \uXXXX escape: line 1 column 3 (char 2)`,
		`"\ud83d\ude0g"`:                `Invalid \uXXXX escape: line 1 column 9 (char 8)`,
		"\"a\tb\"":                      "Invalid control character at: line 1 column 3 (char 2)",
		"-":                             "Expecting value: line 1 column 1 (char 0)",
		"01":                            "Extra data: line 1 column 2 (char 1)",
		"1.e5":                          "Extra data: line 1 column 2 (char 1)",
		"1e+":                           "Extra data: line 1 column 2 (char 1)",
		"-Infinit":                      "Expecting value: line 1 column 1 (char 0)",
		strings.Repeat("9", 4301):       "Exceeds the limit (4300 digits) for integer string conversion: value has 4301 digits; use sys.set_int_max_str_digits() to increase the limit",
		"-" + strings.Repeat("9", 4301): "Exceeds the limit (4300 digits) for integer string conversion: value has 4301 digits; use sys.set_int_max_str_digits() to increase the limit",
	} {
		if _, err := loadJSON(text); err == nil || err.Error() != want {
			t.Errorf("%.20q:\n got %v\nwant %s", text, err, want)
		}
	}
}

// Python keeps half a surrogate pair as it is; Go's text cannot, and holds U+FFFD for it.
func TestHalfASurrogatePairIsReadAsTheReplacementCharacter(t *testing.T) {
	for text, want := range map[string]string{
		`"\ud83dA"`: "\ufffdA", `"\udc00\ud83d"`: "\ufffd\ufffd", `"\ud800\ud800"`: "\ufffd\ufffd", `"\ud83d\u00e9"`: "\ufffd\u00e9",
	} {
		if found, err := loadJSON(text); err != nil || found != want {
			t.Errorf("%s: %q, %v", text, found, err)
		}
	}
}

func TestAValueIsWrittenAsPythonsReprWritesIt(t *testing.T) {
	for want, found := range map[string]any{
		"None": nil, "True": true, "5": json.Number("5"), "nan": math.NaN(), "-inf": math.Inf(-1), "0.1": 0.1,
		"['a', {'k': 1.0}]": []any{"a", yamltext.Ordered{{Key: "k", Value: 1.0}}},
		"7":                 7,
	} {
		if got := pythonRepr(found); got != want {
			t.Errorf("%v: %s, want %s", found, got, want)
		}
	}
}

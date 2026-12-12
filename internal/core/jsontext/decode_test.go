package jsontext

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// decodeOne is the one value text holds as Python's json.loads reads it, written with
// its types kept, or the message and position json.JSONDecodeError has.
func decodeOne(text string) string {
	read, failed := loads([]rune(text), false)
	if failed != nil {
		return fmt.Sprintf("%s (char %d)", failed.message, failed.position)
	}
	return typed(read)
}

// Each message is CPython's own, at the character CPython's C reader gives: the words
// and the places are part of what a person is told.
func TestItSaysWhatCPythonSaysWhereCPythonSaysIt(t *testing.T) {
	cases := map[string]string{
		``:                    "Expecting value (char 0)",
		` `:                   "Expecting value (char 1)",
		`x`:                   "Expecting value (char 0)",
		`-`:                   "Expecting value (char 0)",
		`-x`:                  "Expecting value (char 0)",
		`.5`:                  "Expecting value (char 0)",
		`nul`:                 "Expecting value (char 0)",
		`[`:                   "Expecting value (char 1)",
		`[,]`:                 "Expecting value (char 1)",
		`[1,,2]`:              "Expecting value (char 3)",
		`{"a":}`:              "Expecting value (char 5)",
		`[1,`:                 "Expecting value (char 3)",
		`{`:                   "Expecting property name enclosed in double quotes (char 1)",
		`{,}`:                 "Expecting property name enclosed in double quotes (char 1)",
		`{1:2}`:               "Expecting property name enclosed in double quotes (char 1)",
		`{"a":1,`:             "Expecting property name enclosed in double quotes (char 7)",
		`{"a":1,,}`:           "Expecting property name enclosed in double quotes (char 7)",
		`{"a"`:                "Expecting ':' delimiter (char 4)",
		`{"a" 1}`:             "Expecting ':' delimiter (char 5)",
		`[1`:                  "Expecting ',' delimiter (char 2)",
		`[1 2]`:               "Expecting ',' delimiter (char 3)",
		`{"a":1 "b":2}`:       "Expecting ',' delimiter (char 7)",
		`{"a":1`:              "Expecting ',' delimiter (char 6)",
		`[1,]`:                "Illegal trailing comma before end of array (char 2)",
		"[1 ,\n ]":            "Illegal trailing comma before end of array (char 3)",
		`{"a":1,}`:            "Illegal trailing comma before end of object (char 6)",
		`{"a":1 , }`:          "Illegal trailing comma before end of object (char 7)",
		`1 2`:                 "Extra data (char 2)",
		`01`:                  "Extra data (char 1)",
		`1.`:                  "Extra data (char 1)",
		`1e+`:                 "Extra data (char 1)",
		`nullx`:               "Extra data (char 4)",
		`"abc`:                "Unterminated string starting at (char 0)",
		`["abc`:               "Unterminated string starting at (char 1)",
		`"\`:                  "Unterminated string starting at (char 0)",
		`"\"`:                 "Unterminated string starting at (char 0)",
		`"\u1234`:             "Unterminated string starting at (char 0)",
		"\"a\tb\"":            "Invalid control character at (char 2)",
		"\"a\nb\"":            "Invalid control character at (char 2)",
		"\"\x00\"":            "Invalid control character at (char 1)",
		`"\q"`:                `Invalid \escape (char 1)`,
		`"ab\x41"`:            `Invalid \escape (char 3)`,
		`"\u12"`:              `Invalid \uXXXX escape (char 2)`,
		`"\u123`:              `Invalid \uXXXX escape (char 2)`,
		`"\u00zz"`:            `Invalid \uXXXX escape (char 2)`,
		`"\ud83d\u"`:          `Invalid \uXXXX escape (char 8)`,
		`"\ud83d\ude0z"`:      `Invalid \uXXXX escape (char 8)`,
		`"\ud800\uzz00"abcde`: `Invalid \uXXXX escape (char 8)`,
		"\ufeff1":             "Unexpected UTF-8 BOM (decode using utf-8-sig)" + " (char 0)",
	}
	for text, want := range cases {
		if got := decodeOne(text); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

// Each value is the one Python's json gives, type for type.
func TestItReadsWhatCPythonReads(t *testing.T) {
	cases := map[string]string{
		` [ ] `:                                 "[]",
		"\t{ }\r\n":                             "{}",
		`{ "a" : [ 1 , true , false , null ] }`: `{"a":[i1,true,false,null]}`,
		`0`:                                     "i0",
		`-0`:                                    "i0",
		`-0.0`:                                  "f-0.0",
		`12345678901234567890123`:               "i12345678901234567890123",
		`-12`:                                   "i-12",
		`1.5`:                                   "f1.5",
		`1e3`:                                   "f1000.0",
		`1E+3`:                                  "f1000.0",
		`2.5e-3`:                                "f0.0025",
		`0e0`:                                   "f0.0",
		`1e400`:                                 "fInfinity",
		`-1e400`:                                "f-Infinity",
		`1e-400`:                                "f0.0",
		`-1e-400`:                               "f-0.0",
		`9007199254740993.0`:                    "f9007199254740992.0",
		`0.1`:                                   "f0.1",
		`NaN`:                                   "fNaN",
		`Infinity`:                              "fInfinity",
		`-Infinity`:                             "f-Infinity",
		`"\b\f\n\r\t\\\/\""`:                    `"\b\f\n\r\t\\/\""`,
		`"\u0041\u00e9\u20AC"`:                  "\"A\\u00e9\\u20ac\"",
		`"\u0000"`:                              `"\u0000"`,
		`"\ud83d\ude00"`:                        `"\ud83d\ude00"`,
		`"\uD83D\uDE00!"`:                       `"\ud83d\ude00!"`,
		"\"\x7f\"":                              `"\u007f"`,
		`{"a": 1, "b": 2, "a": 3}`:              `{"a":i3,"b":i2}`,
	}
	for text, want := range cases {
		if got := decodeOne(text); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
	if read, _ := loads([]rune("-0.0"), false); !math.Signbit(read.(float64)) {
		t.Error("-0.0 lost its sign")
	}
	if read, _ := loads([]rune("{}"), false); read == nil || reflect.ValueOf(read).IsNil() {
		t.Error("an empty object is an object, not nil")
	}
}

// Python holds half a surrogate pair as a character of its own, which no Go string can:
// it is read as U+FFFD, as encoding/json reads it.
func TestHalfASurrogatePairIsReadAsTheReplacementCharacter(t *testing.T) {
	cases := map[string]string{
		`"\ud800"`:             "\ufffd",
		`"\udc00"`:             "\ufffd",
		`"a\ud83dz"`:           "a\ufffdz",
		`"\ud83d\u0041"`:       "\ufffdA",
		`"\ud83d\ud83d\ude00"`: "\ufffd\U0001f600",
		`"\ud800\ud800"`:       "\ufffd\ufffd",
		`"\ude00\ud83d"`:       "\ufffd\ufffd",
		`"\ud83d\n"`:           "\ufffd\n",
	}
	for text, want := range cases {
		read, failed := loads([]rune(text), false)
		if failed != nil || read != want || !utf8.ValidString(read.(string)) {
			t.Errorf("%s: got %q (%v), want %q", text, read, failed, want)
		}
	}
	// CPython pairs two halves only when the text goes on past them by a character: at
	// the very end of the text the string is unterminated either way.
	if got := decodeOne(`"\ud83d\ude00`); got != "Unterminated string starting at (char 0)" {
		t.Error(got)
	}
}

// Two keys that are different halves are different keys to Python, and one key here: the
// one place where what is read is not what Python reads.
func TestTwoKeysOfDifferentHalvesAreOneKeyHere(t *testing.T) {
	documents, notes := mustParse(t, `{"\ud800": 1, "\ud801": 2}`, false)
	if want := []string{`{"\ufffd":i2}`}; !reflect.DeepEqual(documents, want) {
		t.Errorf("got %v, want %v", documents, want)
	}
	if got := placedRules(notes); !reflect.DeepEqual(got, []placed{{1, 15, "duplicate-key"}}) {
		t.Errorf("got %v", notes)
	}
}

func TestAReaderToldToRefusesNumbersJSONCannotHold(t *testing.T) {
	for _, name := range []string{"NaN", "Infinity", "-Infinity"} {
		_, failed := loads([]rune("[1, "+name+"]"), true)
		if failed == nil || !failed.constant || failed.message != name || failed.position != 4 {
			t.Errorf("%s: got %+v", name, failed)
		}
		if failed.said() != name+", which JSON cannot hold" {
			t.Error(failed.said())
		}
	}
}

func TestAnObjectOfManyKeysKeepsEachKeysFirstPlaceAndLastValue(t *testing.T) {
	var text strings.Builder
	text.WriteString("{")
	for number := range 40 {
		fmt.Fprintf(&text, `"k%d": %d, `, number, number)
	}
	text.WriteString(`"k3": "again", "k30": "again", "new": true}`)
	reading := decoder{text: []rune(text.String())}
	read, _, failed := reading.rawDecode(0)
	if failed != nil || !reading.duplicates {
		t.Fatalf("got %v, duplicates %v", failed, reading.duplicates)
	}
	written := typed(read)
	if !strings.HasPrefix(written, `{"k0":i0,"k1":i1,"k2":i2,"k3":"again","k4":i4,`) ||
		!strings.HasSuffix(written, `"k30":"again","k31":i31,"k32":i32,"k33":i33,"k34":i34,"k35":i35,"k36":i36,"k37":i37,"k38":i38,"k39":i39,"new":true}`) {
		t.Error(written)
	}
}

// White space is what Python's str.isspace says it is, character for character.
func TestWhiteSpaceIsPythons(t *testing.T) {
	python := map[rune]bool{}
	for _, char := range []rune{
		9, 10, 11, 12, 13, 28, 29, 30, 31, 32, 133, 160, 5760, 8192, 8193, 8194, 8195, 8196, 8197,
		8198, 8199, 8200, 8201, 8202, 8232, 8233, 8239, 8287, 12288,
	} {
		python[char] = true
	}
	for char := rune(0); char <= utf8.MaxRune; char++ {
		if isSpace(char) != python[char] {
			t.Errorf("U+%04X: got %v, want %v", char, isSpace(char), python[char])
		}
	}
	if !isBlank([]rune(" \t\u00a0\u2028\x1c")) || isBlank([]rune(" \u200b ")) || !isBlank(nil) {
		t.Error("blank text is text of white space alone")
	}
}

func TestCaseIsFoldedAsPythonFoldsIt(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"Key_1":                   "key_1",
		"STRASSE":                 "strasse",
		"Stra\u00dfe":             "strasse",
		"\u1e9e":                  "ss",
		"\u0130":                  "i\u0307",
		"\u03a3\u03c2\u03c3":      "\u03c3\u03c3\u03c3",
		"\ufb01\ufb03":            "fiffi",
		"\u00c9t\u00e9":           "\u00e9t\u00e9",
		"\u13a0\uab70":            "\u13a0\u13a0",
		"\U00010400":              "\U00010428",
		"\u212a\u017f":            "ks",
		"\u4e2d\u6587 \U0001f600": "\u4e2d\u6587 \U0001f600",
	}
	for text, want := range cases {
		if got := caseFold(text); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
	for index := 1; index < len(folds); index++ {
		if folds[index-1].char >= folds[index].char {
			t.Fatalf("the table is out of order at U+%04X", folds[index].char)
		}
	}
}

func TestTheTextIsSplitIntoTokensAsThePythonSplitsIt(t *testing.T) {
	text := "{a: 'b\\'c', \"d\\\"\": -1.5e3,\n -x /* c */ // d\n$_1 1.e 01 \"e\nf' / /* g"
	want := []string{
		"punct {", "word a", "punct :", "space  ", "quoted 'b\\'c'", "punct ,", "space  ", "string \"d\\\"\"",
		"punct :", "space  ", "number -1.5e3", "punct ,", "space \n ", "word -x", "space  ", "comment /* c */",
		"space  ", "comment // d", "space \n", "word $_1", "space  ", "number 1", "other .", "word e", "space  ",
		"number 0", "number 1", "space  ", "other \"", "word e", "space \n", "word f", "other '", "space  ",
		"other /", "space  ", "other /", "other *", "space  ", "word g",
	}
	got := []string{}
	offset := 0
	for _, token := range tokens([]rune(text)) {
		got = append(got, token.kind+" "+token.text)
		if token.offset != offset || token.length != utf8.RuneCountInString(token.text) {
			t.Errorf("%q is at %d and %d long", token.text, token.offset, token.length)
		}
		offset += token.length
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestAPlaceInTheRepairedTextIsFoundInTheTextAsGiven(t *testing.T) {
	walked := newWalk([]rune("/* a */ {\n  'k': True,\n}"))
	if got := string(walked.text()); got != "  {\n  \"k\": true\n}" {
		t.Errorf("repaired to %q", got)
	}
	// Repaired, the text is: a space for the comment, " {", a new line, the key, ": true".
	cases := map[int][2]int{0: {1, 1}, 1: {1, 8}, 2: {1, 9}, 6: {2, 3}, 8: {2, 5}, 9: {2, 6}, 11: {2, 8}, 14: {2, 11}, 15: {2, 13}, 16: {3, 1}, 17: {3, 1}, 99: {3, 1}}
	for position, want := range cases {
		line, column := walked.original(position)
		if got := [2]int{line, column}; got != want {
			t.Errorf("position %d: got %v, want %v", position, got, want)
		}
	}
	if line, column := newWalk(nil).original(0); line != 1 || column != 1 {
		t.Errorf("in no text at all: got %d:%d", line, column)
	}
}

func TestPlacesTakesANumberJSONCannotHoldForAKeyNoPathNames(t *testing.T) {
	places, err := NewPlaces("{-Infinity: 1, Infinity: [2], 3: 4}")
	if err != nil {
		t.Fatal(err)
	}
	if got := at(places, []any{3}, false, 0); got != [2]int{1, 34} || len(places.found) != 2 {
		t.Errorf("got %v of %d", got, len(places.found))
	}
}

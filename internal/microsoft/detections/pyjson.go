package detections

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"unicode/utf16"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Reading JSON as Python's json.loads reads it, for the files a repository gives (tables,
// action types): the same document, and for text that is not JSON the same words, at the
// same line and column, since a message of ours quotes them ("x.json is not JSON: ...").
//
// What it reads is in core/value's shape: an object with its keys in order (a key written
// twice keeps its first place and its last value, as a Python dict does), a list, text, a
// whole number of any size, a float (NaN and the infinities too, which Python reads), true
// or false, and nil for null.

// byteOrderMark is the character some editors start a file with, which Python refuses.
const byteOrderMark = 0xfeff

// maxDigits is the most digits Python reads a whole number of, before it refuses.
const maxDigits = 4300

// loadJSON is the document text holds: an error in the words of Python's JSONDecodeError
// when it is not JSON.
func loadJSON(text string) (any, error) {
	reader := jsonReader{text: []rune(text)}
	if len(reader.text) > 0 && reader.text[0] == byteOrderMark {
		return nil, reader.failure("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	found, end, err := reader.read(reader.skipSpace(0))
	if err != nil {
		return nil, err
	}
	if end = reader.skipSpace(end); end != len(reader.text) {
		return nil, reader.failure("Extra data", end)
	}
	return found, nil
}

// jsonReader reads its text by character, as Python does, so that every place it names is
// counted as Python counts it.
type jsonReader struct {
	text []rune
}

// failure is Python's JSONDecodeError: what is wrong, and the line, column and character.
func (r jsonReader) failure(message string, at int) error {
	line, column := placeAt(r.text, at)
	return fmt.Errorf("%s: line %d column %d (char %d)", message, line, column, at)
}

// is reports whether the character at index is char: false past the end.
func (r jsonReader) is(index int, char rune) bool {
	return index < len(r.text) && r.text[index] == char
}

// skipSpace is the index of the first character at or after index that is not one of
// JSON's four spaces.
func (r jsonReader) skipSpace(index int) int {
	for index < len(r.text) && strings.ContainsRune(" \t\n\r", r.text[index]) {
		index++
	}
	return index
}

// read is the value starting at index, and the index after it.
func (r jsonReader) read(index int) (found any, end int, err error) {
	if index >= len(r.text) {
		return nil, 0, r.failure("Expecting value", index)
	}
	switch r.text[index] {
	case '"':
		return r.str(index + 1)
	case '{':
		return r.object(index + 1)
	case '[':
		return r.list(index + 1)
	}
	for _, constant := range jsonConstants {
		if startsWith(r.text, index, constant.word) {
			return constant.value, index + len(constant.word), nil
		}
	}
	return r.number(index)
}

// jsonConstants are the words JSON has, and the three Python reads beside them.
var jsonConstants = []struct {
	word  string
	value any
}{
	{"null", nil}, {"true", true}, {"false", false},
	{"NaN", math.NaN()}, {"Infinity", math.Inf(1)}, {"-Infinity", math.Inf(-1)},
}

// object is the object whose { is before index, and the index after its }.
func (r jsonReader) object(index int) (any, int, error) {
	object := yamltext.Ordered{}
	places := map[string]int{}
	index = r.skipSpace(index)
	if r.is(index, '}') {
		return object, index + 1, nil
	}
	for {
		if !r.is(index, '"') {
			return nil, 0, r.failure("Expecting property name enclosed in double quotes", index)
		}
		key, end, err := r.str(index + 1)
		if err != nil {
			return nil, 0, err
		}
		index = r.skipSpace(end)
		if !r.is(index, ':') {
			return nil, 0, r.failure("Expecting ':' delimiter", index)
		}
		held, end, err := r.read(r.skipSpace(index + 1))
		if err != nil {
			return nil, 0, err
		}
		if place, seen := places[key]; seen {
			object[place].Value = held
		} else {
			places[key] = len(object)
			object = append(object, yamltext.Pair{Key: key, Value: held})
		}
		index = r.skipSpace(end)
		if r.is(index, '}') {
			return object, index + 1, nil
		}
		if !r.is(index, ',') {
			return nil, 0, r.failure("Expecting ',' delimiter", index)
		}
		comma := index
		if index = r.skipSpace(index + 1); r.is(index, '}') {
			return nil, 0, r.failure("Illegal trailing comma before end of object", comma)
		}
	}
}

// list is the list whose [ is before index, and the index after its ].
func (r jsonReader) list(index int) (any, int, error) {
	list := []any{}
	index = r.skipSpace(index)
	if r.is(index, ']') {
		return list, index + 1, nil
	}
	for {
		item, end, err := r.read(index)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, item)
		index = r.skipSpace(end)
		if r.is(index, ']') {
			return list, index + 1, nil
		}
		if !r.is(index, ',') {
			return nil, 0, r.failure("Expecting ',' delimiter", index)
		}
		comma := index
		if index = r.skipSpace(index + 1); r.is(index, ']') {
			return nil, 0, r.failure("Illegal trailing comma before end of array", comma)
		}
	}
}

// jsonEscapes are what JSON reads after a backslash, but for \u.
var jsonEscapes = map[rune]rune{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// str is the text of the string whose opening quote is before index, and the index after
// its closing one.
func (r jsonReader) str(index int) (string, int, error) {
	begin := index - 1
	var text strings.Builder
	for {
		if index >= len(r.text) {
			return "", 0, r.failure("Unterminated string starting at", begin)
		}
		char := r.text[index]
		switch {
		case char == '"':
			return text.String(), index + 1, nil
		case char != '\\' && char <= 0x1f:
			return "", 0, r.failure("Invalid control character at", index)
		case char != '\\':
			text.WriteRune(char)
			index++
			continue
		}
		if index+1 >= len(r.text) {
			return "", 0, r.failure("Unterminated string starting at", begin)
		}
		if r.text[index+1] != 'u' {
			escaped, known := jsonEscapes[r.text[index+1]]
			if !known {
				return "", 0, r.failure(`Invalid \escape`, index)
			}
			text.WriteRune(escaped)
			index += 2
			continue
		}
		coded, end, err := r.coded(index + 2)
		if err != nil {
			return "", 0, err
		}
		text.WriteRune(coded)
		index = end
	}
}

// coded is the character a \uXXXX escape names, its four digits starting at index, and the
// index after it: with the escape after it, when the two are a surrogate pair. Python
// keeps half a pair as it is; Go's text cannot hold one, so it becomes U+FFFD.
func (r jsonReader) coded(index int) (rune, int, error) {
	first, err := r.hex4(index)
	if err != nil {
		return 0, 0, err
	}
	end := index + 4
	if utf16.IsSurrogate(first) && first < 0xdc00 && end+6 < len(r.text) && r.text[end] == '\\' && r.text[end+1] == 'u' {
		second, err := r.hex4(end + 2)
		if err != nil {
			return 0, 0, err
		}
		if second >= 0xdc00 && second <= 0xdfff {
			return utf16.DecodeRune(first, second), end + 6, nil
		}
	}
	return first, end, nil
}

// hex4 is the number the four hexadecimal digits at index write.
func (r jsonReader) hex4(index int) (rune, error) {
	if index+4 > len(r.text) {
		return 0, r.failure(`Invalid \uXXXX escape`, index-1)
	}
	var number rune
	for _, digit := range r.text[index : index+4] {
		if !isHex(digit) {
			return 0, r.failure(`Invalid \uXXXX escape`, index-1)
		}
		number = number<<4 | hexValue(digit)
	}
	return number, nil
}

// hexValue is the number a hexadecimal digit writes.
func hexValue(digit rune) rune {
	switch {
	case digit >= 'a':
		return digit - 'a' + 10
	case digit >= 'A':
		return digit - 'A' + 10
	}
	return digit - '0'
}

// number is the number starting at index, and the index after it: a whole number when it
// is written with no point and no exponent, else a float.
func (r jsonReader) number(index int) (any, int, error) {
	end := index
	if r.is(end, '-') {
		end++
	}
	switch {
	case r.is(end, '0'):
		end++
	case end < len(r.text) && isDigit(r.text[end]):
		end = runEnd(r.text, end, isDigit)
	default:
		return nil, 0, r.failure("Expecting value", index)
	}
	whole := true
	if r.is(end, '.') && end+1 < len(r.text) && isDigit(r.text[end+1]) {
		whole = false
		end = runEnd(r.text, end+2, isDigit)
	}
	if r.is(end, 'e') || r.is(end, 'E') {
		digits := end + 1
		if r.is(digits, '-') || r.is(digits, '+') {
			digits++
		}
		if digits < len(r.text) && isDigit(r.text[digits]) {
			whole = false
			end = runEnd(r.text, digits, isDigit)
		}
	}
	written := string(r.text[index:end])
	if !whole {
		parsed, _ := jsontext.ParseFloat(written)
		return parsed, end, nil
	}
	if digits := len(strings.TrimPrefix(written, "-")); digits > maxDigits {
		// Python's own words, capital and all, as every failure here is.
		refusal := fmt.Sprintf("Exceeds the limit (%d digits) for integer string conversion: value has %d digits; "+
			"use sys.set_int_max_str_digits() to increase the limit", maxDigits, digits)
		return nil, 0, errors.New(refusal)
	}
	number, _ := new(big.Int).SetString(written, 10)
	return value.FromBig(number), end, nil
}

// pythonRepr is a JSON value as Python's repr writes it: 'text', 5, 1.5, True, None.
func pythonRepr(found any) string {
	switch v := found.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	case string:
		return util.PythonRepr(v)
	case json.Number:
		return v.String()
	case float64:
		return pythonFloat(v)
	case []any:
		items := make([]string, len(v))
		for index, item := range v {
			items[index] = pythonRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case yamltext.Ordered:
		pairs := make([]string, len(v))
		for index, pair := range v {
			pairs[index] = util.PythonRepr(pair.Key) + ": " + pythonRepr(pair.Value)
		}
		return "{" + strings.Join(pairs, ", ") + "}"
	}
	return fmt.Sprint(found)
}

// pythonFloat is a float as Python's repr writes it: as JSON has it, but for the three
// JSON has no word for.
func pythonFloat(number float64) string {
	switch {
	case math.IsNaN(number):
		return "nan"
	case math.IsInf(number, 1):
		return "inf"
	case math.IsInf(number, -1):
		return "-inf"
	}
	return jsontext.Float(number)
}

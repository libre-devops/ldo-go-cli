package logicapps

import (
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
)

// JSON as Python's json module reads and writes it, for json(), string() and Parse JSON:
// what it takes (NaN and Infinity among it), what it refuses, and the words it refuses
// in, with the line, column and character of the fault.

// loads is json.loads(text): the value as the evaluator holds it, or the ValueError
// Python raises, saying where.
func loads(text string) (any, error) {
	reader := &jsonReader{text: []rune(text)}
	if len(reader.text) > 0 && reader.text[0] == 0xfeff {
		return nil, reader.fault("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	found, end, err := reader.value(reader.skipSpace(0))
	if err != nil {
		return nil, err
	}
	end = reader.skipSpace(end)
	if end != len(reader.text) {
		return nil, reader.fault("Extra data", end)
	}
	return found, nil
}

type jsonReader struct{ text []rune }

// fault is the error Python raises for JSON it cannot read: what is wrong, then the line,
// column and character it is wrong at.
func (r *jsonReader) fault(message string, position int) error {
	line, column := 1, position+1
	for index := 0; index < position && index < len(r.text); index++ {
		if r.text[index] == '\n' {
			line++
			column = position - index
		}
	}
	return raise("ValueError", "%s: line %d column %d (char %d)", message, line, column, position)
}

// at is the character at index, and 0 past the end.
func (r *jsonReader) at(index int) rune {
	if index >= 0 && index < len(r.text) {
		return r.text[index]
	}
	return 0
}

func (r *jsonReader) skipSpace(index int) int {
	for index < len(r.text) && strings.ContainsRune(" \t\n\r", r.text[index]) {
		index++
	}
	return index
}

// word reports whether the text at index starts with word.
func (r *jsonReader) word(index int, word string) bool {
	characters := []rune(word)
	if index+len(characters) > len(r.text) {
		return false
	}
	for offset, char := range characters {
		if r.text[index+offset] != char {
			return false
		}
	}
	return true
}

// value reads one JSON value starting at index, and says where it ends.
func (r *jsonReader) value(index int) (any, int, error) {
	if index >= len(r.text) {
		return nil, 0, r.fault("Expecting value", index)
	}
	switch r.text[index] {
	case '"':
		return r.quoted(index + 1)
	case '{':
		return r.object(index + 1)
	case '[':
		return r.array(index + 1)
	case 'n':
		if r.word(index, "null") {
			return nil, index + 4, nil
		}
	case 't':
		if r.word(index, "true") {
			return true, index + 4, nil
		}
	case 'f':
		if r.word(index, "false") {
			return false, index + 5, nil
		}
	case 'N':
		if r.word(index, "NaN") {
			return readNaN, index + 3, nil
		}
	case 'I':
		if r.word(index, "Infinity") {
			return math.Inf(1), index + 8, nil
		}
	case '-':
		if r.word(index, "-Infinity") {
			return math.Inf(-1), index + 9, nil
		}
	}
	return r.number(index)
}

func isDigit(char rune) bool { return char >= '0' && char <= '9' }

// number reads a JSON number: a float when it has a fraction or an exponent, else a whole
// number.
func (r *jsonReader) number(start int) (any, int, error) {
	index := start
	if r.at(index) == '-' {
		index++
		if index >= len(r.text) {
			return nil, 0, r.fault("Expecting value", start)
		}
	}
	switch {
	case r.at(index) >= '1' && r.at(index) <= '9':
		for isDigit(r.at(index)) {
			index++
		}
	case r.at(index) == '0':
		index++
	default:
		return nil, 0, r.fault("Expecting value", start)
	}
	isFloat := false
	if r.at(index) == '.' && isDigit(r.at(index+1)) {
		isFloat = true
		index += 2
		for isDigit(r.at(index)) {
			index++
		}
	}
	if (r.at(index) == 'e' || r.at(index) == 'E') && index < len(r.text)-1 {
		exponent := index + 1
		if (r.at(exponent) == '-' || r.at(exponent) == '+') && exponent < len(r.text)-1 {
			exponent++
		}
		for isDigit(r.at(exponent)) {
			exponent++
		}
		if isDigit(r.at(exponent - 1)) {
			isFloat = true
			index = exponent
		}
	}
	written := string(r.text[start:index])
	if isFloat {
		parsed, _ := strconv.ParseFloat(written, 64) // one too big is an infinity, as in Python
		return parsed, index, nil
	}
	digits := len(strings.TrimPrefix(written, "-"))
	if digits > longest {
		return nil, 0, raise("ValueError", "Exceeds the limit (%d digits) for integer string conversion: value has %d digits; "+
			"use sys.set_int_max_str_digits() to increase the limit", longest, digits)
	}
	whole, _ := new(big.Int).SetString(written, 10)
	return whole, index, nil
}

func (r *jsonReader) array(index int) (any, int, error) {
	items := []any{}
	index = r.skipSpace(index)
	if r.at(index) == ']' && index < len(r.text) {
		return newList(items), index + 1, nil
	}
	for {
		item, end, err := r.value(index)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
		index = r.skipSpace(end)
		if index < len(r.text) && r.text[index] == ']' {
			return newList(items), index + 1, nil
		}
		if index >= len(r.text) || r.text[index] != ',' {
			return nil, 0, r.fault("Expecting ',' delimiter", index)
		}
		comma := index
		index = r.skipSpace(index + 1)
		if index < len(r.text) && r.text[index] == ']' {
			return nil, 0, r.fault("Illegal trailing comma before end of array", comma)
		}
	}
}

func (r *jsonReader) object(index int) (any, int, error) {
	object := &dict{}
	index = r.skipSpace(index)
	if index < len(r.text) && r.text[index] == '}' {
		return object, index + 1, nil
	}
	for {
		if index >= len(r.text) || r.text[index] != '"' {
			return nil, 0, r.fault("Expecting property name enclosed in double quotes", index)
		}
		key, end, err := r.quoted(index + 1)
		if err != nil {
			return nil, 0, err
		}
		index = r.skipSpace(end)
		if index >= len(r.text) || r.text[index] != ':' {
			return nil, 0, r.fault("Expecting ':' delimiter", index)
		}
		index = r.skipSpace(index + 1)
		held, end, err := r.value(index)
		if err != nil {
			return nil, 0, err
		}
		object.set(key, held)
		index = r.skipSpace(end)
		if index < len(r.text) && r.text[index] == '}' {
			return object, index + 1, nil
		}
		if index >= len(r.text) || r.text[index] != ',' {
			return nil, 0, r.fault("Expecting ',' delimiter", index)
		}
		comma := index
		index = r.skipSpace(index + 1)
		if index < len(r.text) && r.text[index] == '}' {
			return nil, 0, r.fault("Illegal trailing comma before end of object", comma)
		}
	}
}

// quoted reads a JSON string whose first character (after its quote) is at index, and
// says where what follows its closing quote starts.
func (r *jsonReader) quoted(index int) (any, int, error) {
	begin := index - 1
	var out strings.Builder
	for {
		next := index
		for next < len(r.text) && r.text[next] != '"' && r.text[next] != '\\' {
			if r.text[next] <= 0x1f {
				return nil, 0, r.fault("Invalid control character at", next)
			}
			next++
		}
		if next >= len(r.text) {
			return nil, 0, r.fault("Unterminated string starting at", begin)
		}
		out.WriteString(string(r.text[index:next]))
		if r.text[next] == '"' {
			return out.String(), next + 1, nil
		}
		next++
		if next == len(r.text) {
			return nil, 0, r.fault("Unterminated string starting at", begin)
		}
		if r.text[next] != 'u' {
			escaped, ok := jsonEscapes[r.text[next]]
			if !ok {
				return nil, 0, r.fault("Invalid \\escape", next-1)
			}
			out.WriteRune(escaped)
			index = next + 1
			continue
		}
		char, end, err := r.unicodeEscape(next + 1)
		if err != nil {
			return nil, 0, err
		}
		out.WriteRune(char)
		index = end
	}
}

var jsonEscapes = map[rune]rune{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// unicodeEscape reads the four hex digits of a \u escape starting at index, and the
// second escape of a surrogate pair when one follows. Half a pair on its own is not a
// character Go's text can hold, so it is read as U+FFFD.
func (r *jsonReader) unicodeEscape(index int) (rune, int, error) {
	end := index + 4
	if end > len(r.text) {
		return 0, 0, r.fault("Invalid \\uXXXX escape", index-1)
	}
	char, ok := r.hex(index)
	if !ok {
		return 0, 0, r.fault("Invalid \\uXXXX escape", index-1)
	}
	if utf16.IsSurrogate(char) && char < 0xdc00 && end+6 < len(r.text) && r.text[end] == '\\' && r.text[end+1] == 'u' {
		second, ok := r.hex(end + 2)
		if !ok {
			return 0, 0, r.fault("Invalid \\uXXXX escape", end+1)
		}
		if second >= 0xdc00 && second <= 0xdfff {
			return utf16.DecodeRune(char, second), end + 6, nil
		}
	}
	if utf16.IsSurrogate(char) {
		char = utf8.RuneError
	}
	return char, end, nil
}

// hex is the four hex digits at index as a number, and whether they are four hex digits.
func (r *jsonReader) hex(index int) (rune, bool) {
	var char rune
	for offset := range 4 {
		digit := digitValue(byte(min(r.at(index+offset), 0x7f)))
		if digit > 15 {
			return 0, false
		}
		char = char<<4 | rune(digit)
	}
	return char, true
}

// dumps is json.dumps(value): one line, ASCII only, NaN and Infinity as Python writes
// them, and the ValueError Python raises for a list that holds itself.
func dumps(found any) (string, error) {
	var out strings.Builder
	if err := writeJSON(&out, found, map[any]bool{}); err != nil {
		return "", err
	}
	return out.String(), nil
}

func writeJSON(out *strings.Builder, found any, open map[any]bool) error {
	switch held := found.(type) {
	case nil:
		out.WriteString("null")
	case bool:
		out.WriteString(strconv.FormatBool(held))
	case string:
		out.WriteString(jsontext.Quote(held))
	case *big.Int:
		out.WriteString(wholeText(held))
	case float64:
		out.WriteString(jsontext.Float(held))
	case *notNumber:
		out.WriteString("NaN")
	case *list:
		if open[held] {
			return circular()
		}
		open[held] = true
		defer delete(open, held)
		out.WriteString("[")
		for index, item := range held.items {
			if index > 0 {
				out.WriteString(", ")
			}
			if err := writeJSON(out, item, open); err != nil {
				return err
			}
		}
		out.WriteString("]")
	case *dict:
		if open[held] {
			return circular()
		}
		open[held] = true
		defer delete(open, held)
		out.WriteString("{")
		for index, key := range held.keys {
			if index > 0 {
				out.WriteString(", ")
			}
			out.WriteString(jsontext.Quote(keyText(key)) + ": ")
			if err := writeJSON(out, held.values[index], open); err != nil {
				return err
			}
		}
		out.WriteString("}")
	}
	return nil
}

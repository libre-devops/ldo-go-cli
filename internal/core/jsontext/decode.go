package jsontext

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// This file reads JSON as CPython's json module does (its C reader, _json.c), because
// what that reader says, and where, is part of what this tool prints: "Expecting value",
// "Illegal trailing comma before end of array", and the character each is placed at. Go's
// encoding/json words them differently and stops at other places, so the reader here
// follows the C one step for step. Every place is counted in characters, as Python
// counts them.

const (
	// maxDepth is how deep arrays and objects may nest, as CPython reads them, which also
	// keeps a hostile file from exhausting the stack.
	maxDepth = 9998
	// tooDeep is what is said of text nested deeper, at the start of its document.
	tooDeep = "Nested too deep to read"
	// maxIntDigits is the most digits Python's int() reads (sys.get_int_max_str_digits).
	maxIntDigits = 4300
)

// tooManyDigits is what is said of a whole number Python's int() refuses, which is a
// ValueError there as text that is not JSON is.
var tooManyDigits = fmt.Sprintf("A whole number of more than %d digits", maxIntDigits)

// decodeError is where and why reading stopped: CPython's own message (its
// json.JSONDecodeError), or with constant the name of a NaN, Infinity or -Infinity met
// by a reader told to refuse them.
type decodeError struct {
	message  string
	position int
	constant bool
}

// said is the failure as the notes word it, after "not JSON: ".
func (e *decodeError) said() string {
	if e.constant {
		return e.message + ", which JSON cannot hold"
	}
	return e.message
}

func syntaxError(message string, position int) *decodeError {
	return &decodeError{message: message, position: position}
}

// expectingValue is what CPython says where a value should start and none does.
func expectingValue(position int) *decodeError {
	return syntaxError("Expecting value", position)
}

// decoder reads values from text as CPython's json.JSONDecoder does.
type decoder struct {
	text []rune
	// refuseConstants refuses NaN, Infinity and -Infinity, which Python's json reads as
	// floats unless its parse_constant raises.
	refuseConstants bool
	// limitDigits refuses a whole number too long for Python's int().
	limitDigits bool
	// duplicates is whether any object read so far gave a key twice.
	duplicates bool
	depth      int
}

// loads is Python's json.loads: the one value text holds, with nothing but JSON's white
// space around it.
func loads(text []rune, refuseConstants bool) (any, *decodeError) {
	if len(text) > 0 && text[0] == '\ufeff' {
		return nil, syntaxError("Unexpected UTF-8 BOM (decode using utf-8-sig)", 0)
	}
	reading := decoder{text: text, refuseConstants: refuseConstants, limitDigits: true}
	value, end, failed := reading.rawDecode(skipSpace(text, 0))
	if failed != nil {
		return nil, failed
	}
	end = skipSpace(text, end)
	if end != len(text) {
		return nil, syntaxError("Extra data", end)
	}
	return value, nil
}

// skipSpace is the first position at or after position that is not JSON's white space.
func skipSpace(text []rune, position int) int {
	for position < len(text) && isJSONSpace(text[position]) {
		position++
	}
	return position
}

// isJSONSpace reports whether char is one of the four characters JSON takes as space.
func isJSONSpace(char rune) bool {
	return char == ' ' || char == '\t' || char == '\n' || char == '\r'
}

func isDigit(char rune) bool {
	return char >= '0' && char <= '9'
}

// rawDecode is Python's JSONDecoder.raw_decode: the value that starts at position, and
// where it ends.
func (d *decoder) rawDecode(position int) (any, int, *decodeError) {
	value, end, failed := d.scanOnce(position)
	if failed != nil && failed.message == tooDeep {
		failed.position = position
	}
	return value, end, failed
}

// scanOnce reads one value of any kind (scan_once_unicode).
func (d *decoder) scanOnce(idx int) (any, int, *decodeError) {
	if idx >= len(d.text) {
		return nil, 0, expectingValue(idx)
	}
	switch d.text[idx] {
	case '"':
		text, end, failed := d.scanString(idx + 1)
		if failed != nil {
			return nil, 0, failed
		}
		return text, end, nil
	case '{', '[':
		return d.nested(idx)
	case 'n':
		if d.reads(idx, "null") {
			return nil, idx + 4, nil
		}
	case 't':
		if d.reads(idx, "true") {
			return true, idx + 4, nil
		}
	case 'f':
		if d.reads(idx, "false") {
			return false, idx + 5, nil
		}
	case 'N':
		if d.reads(idx, "NaN") {
			return d.constant("NaN", idx)
		}
	case 'I':
		if d.reads(idx, "Infinity") {
			return d.constant("Infinity", idx)
		}
	case '-':
		if d.reads(idx, "-Infinity") {
			return d.constant("-Infinity", idx)
		}
	}
	return d.number(idx)
}

// reads reports whether word is written at idx.
func (d *decoder) reads(idx int, word string) bool {
	if idx+len(word) > len(d.text) {
		return false
	}
	for offset, char := range word {
		if d.text[idx+offset] != char {
			return false
		}
	}
	return true
}

// nested reads the object or array whose bracket is at idx, one level deeper.
func (d *decoder) nested(idx int) (any, int, *decodeError) {
	if d.depth >= maxDepth {
		return nil, 0, syntaxError(tooDeep, idx)
	}
	d.depth++
	defer func() { d.depth-- }()
	if d.text[idx] == '{' {
		return d.object(idx + 1)
	}
	return d.array(idx + 1)
}

// constant reads NaN, Infinity or -Infinity as the float Python's json gives, or
// refuses it (_parse_constant).
func (d *decoder) constant(name string, idx int) (any, int, *decodeError) {
	if d.refuseConstants {
		return nil, 0, &decodeError{message: name, position: idx, constant: true}
	}
	number := math.NaN()
	switch name {
	case "Infinity":
		number = math.Inf(1)
	case "-Infinity":
		number = math.Inf(-1)
	}
	return number, idx + len(name), nil
}

// object reads an object from the character after its opening brace
// (_parse_object_unicode).
func (d *decoder) object(idx int) (any, int, *decodeError) {
	text, last := d.text, len(d.text)-1
	var read pairs
	idx = skipSpace(text, idx)
	if idx > last || text[idx] != '}' {
		for {
			if idx > last || text[idx] != '"' {
				return nil, 0, syntaxError("Expecting property name enclosed in double quotes", idx)
			}
			key, next, failed := d.scanString(idx + 1)
			if failed != nil {
				return nil, 0, failed
			}
			idx = skipSpace(text, next)
			if idx > last || text[idx] != ':' {
				return nil, 0, syntaxError("Expecting ':' delimiter", idx)
			}
			idx = skipSpace(text, idx+1)
			value, next, failed := d.scanOnce(idx)
			if failed != nil {
				return nil, 0, failed
			}
			if read.set(key, value) {
				d.duplicates = true
			}
			idx = skipSpace(text, next)
			if idx <= last && text[idx] == '}' {
				break
			}
			if idx > last || text[idx] != ',' {
				return nil, 0, syntaxError("Expecting ',' delimiter", idx)
			}
			comma := idx
			idx = skipSpace(text, idx+1)
			if idx <= last && text[idx] == '}' {
				return nil, 0, syntaxError("Illegal trailing comma before end of object", comma)
			}
		}
	}
	return read.object(), idx + 1, nil
}

// array reads an array from the character after its opening bracket
// (_parse_array_unicode).
func (d *decoder) array(idx int) (any, int, *decodeError) {
	text, last := d.text, len(d.text)-1
	items := []any{}
	idx = skipSpace(text, idx)
	if idx > last || text[idx] != ']' {
		for {
			value, next, failed := d.scanOnce(idx)
			if failed != nil {
				return nil, 0, failed
			}
			items = append(items, value)
			idx = skipSpace(text, next)
			if idx <= last && text[idx] == ']' {
				break
			}
			if idx > last || text[idx] != ',' {
				return nil, 0, syntaxError("Expecting ',' delimiter", idx)
			}
			comma := idx
			idx = skipSpace(text, idx+1)
			if idx <= last && text[idx] == ']' {
				return nil, 0, syntaxError("Illegal trailing comma before end of array", comma)
			}
		}
	}
	return items, idx + 1, nil
}

// number reads a number that starts at start (_match_number_unicode): a whole number
// when it has no fraction and no exponent, else a float.
func (d *decoder) number(start int) (any, int, *decodeError) {
	text, last := d.text, len(d.text)-1
	idx := start
	if text[idx] == '-' {
		idx++
		if idx > last {
			return nil, 0, expectingValue(start)
		}
	}
	switch {
	case text[idx] >= '1' && text[idx] <= '9':
		idx++
		for idx <= last && isDigit(text[idx]) {
			idx++
		}
	case text[idx] == '0':
		idx++
	default:
		return nil, 0, expectingValue(start)
	}
	isFloat := false
	if idx < last && text[idx] == '.' && isDigit(text[idx+1]) {
		isFloat = true
		idx += 2
		for idx <= last && isDigit(text[idx]) {
			idx++
		}
	}
	if idx < last && (text[idx] == 'e' || text[idx] == 'E') {
		exponent := idx
		idx++
		if idx < last && (text[idx] == '-' || text[idx] == '+') {
			idx++
		}
		for idx <= last && isDigit(text[idx]) {
			idx++
		}
		if isDigit(text[idx-1]) {
			isFloat = true
		} else {
			idx = exponent // an e with no digits after it is not part of the number
		}
	}
	written := string(text[start:idx])
	if isFloat {
		return float(written), idx, nil
	}
	if d.limitDigits && len(strings.TrimPrefix(written, "-")) > maxIntDigits {
		return nil, 0, syntaxError(tooManyDigits, start)
	}
	return whole(written), idx, nil
}

// float is a number written with a fraction or an exponent as Python's float() reads it:
// correctly rounded, and an infinity when it is too big to hold.
func float(written string) float64 {
	number, _ := strconv.ParseFloat(written, 64) // out of range is an infinity, as in Python
	return number
}

// whole is a whole number as Python's int() reads it: any size, and -0 is 0.
func whole(written string) json.Number {
	if written == "-0" {
		return json.Number("0")
	}
	return json.Number(written)
}

// scanString reads a string from the character after its opening quote, and gives where
// it ends (scanstring_unicode). A \u escape of half a surrogate pair with no other half
// is a character no Go string can hold, so it is read as U+FFFD, as encoding/json reads
// it.
func (d *decoder) scanString(end int) (string, int, *decodeError) {
	text, length := d.text, len(d.text)
	begin := end - 1
	var held strings.Builder
	for {
		next := end
		for next < length && text[next] != '"' && text[next] != '\\' {
			if text[next] <= 0x1f {
				return "", 0, syntaxError("Invalid control character at", next)
			}
			next++
		}
		if next >= length {
			return "", 0, syntaxError("Unterminated string starting at", begin)
		}
		held.WriteString(string(text[end:next]))
		if text[next] == '"' {
			return held.String(), next + 1, nil
		}
		next++
		if next == length {
			return "", 0, syntaxError("Unterminated string starting at", begin)
		}
		var char rune
		var failed *decodeError
		if text[next] == 'u' {
			char, end, failed = d.unicodeEscape(next + 1)
		} else {
			char, end, failed = simpleEscape(text[next]), next+1, nil
			if char == 0 {
				failed = syntaxError("Invalid \\escape", next-1)
			}
		}
		if failed != nil {
			return "", 0, failed
		}
		if !utf8.ValidRune(char) {
			char = utf8.RuneError // half a surrogate pair
		}
		held.WriteRune(char)
	}
}

// simpleEscape is the character a backslash and char stand for, or 0 when JSON has no
// such escape.
func simpleEscape(char rune) rune {
	switch char {
	case '"', '\\', '/':
		return char
	case 'b':
		return '\b'
	case 'f':
		return '\f'
	case 'n':
		return '\n'
	case 'r':
		return '\r'
	case 't':
		return '\t'
	}
	return 0
}

// unicodeEscape reads the four hex digits of a \u escape from next, and of the \u escape
// after it when the two make a surrogate pair, and gives the character and where the
// escape ends.
func (d *decoder) unicodeEscape(next int) (rune, int, *decodeError) {
	text, length := d.text, len(d.text)
	end := next + 4
	if end > length {
		return 0, 0, syntaxError("Invalid \\uXXXX escape", next-1)
	}
	char, ok := hexDigits(text[next:end])
	if !ok {
		return 0, 0, syntaxError("Invalid \\uXXXX escape", end-5)
	}
	// CPython looks for the other half only when the text goes on past it.
	if isHighSurrogate(char) && end+6 < length && text[end] == '\\' && text[end+1] == 'u' {
		low, ok := hexDigits(text[end+2 : end+6])
		if !ok {
			return 0, 0, syntaxError("Invalid \\uXXXX escape", end+1)
		}
		if isLowSurrogate(low) {
			return 0x10000 + (char-0xd800)<<10 + (low - 0xdc00), end + 6, nil
		}
	}
	return char, end, nil
}

// hexDigits is the number four hex digits write, and whether they are all hex digits.
func hexDigits(digits []rune) (rune, bool) {
	var number rune
	for _, digit := range digits {
		number <<= 4
		switch {
		case digit >= '0' && digit <= '9':
			number |= digit - '0'
		case digit >= 'a' && digit <= 'f':
			number |= digit - 'a' + 10
		case digit >= 'A' && digit <= 'F':
			number |= digit - 'A' + 10
		default:
			return 0, false
		}
	}
	return number, true
}

func isHighSurrogate(char rune) bool {
	return char >= 0xd800 && char <= 0xdbff
}

func isLowSurrogate(char rune) bool {
	return char >= 0xdc00 && char <= 0xdfff
}

// pairs gathers an object's keys and values as a Python dict does: a key given again
// keeps the place it had and takes the new value.
type pairs struct {
	read yamltext.Ordered
	// places is where each key is in read, kept once there are enough keys for looking
	// through them all to cost more than a map.
	places map[string]int
}

// set gives key its value, and reports whether the key was already there.
func (p *pairs) set(key string, value any) bool {
	if at, found := p.find(key); found {
		p.read[at].Value = value
		return true
	}
	if p.places != nil {
		p.places[key] = len(p.read)
	}
	p.read = append(p.read, yamltext.Pair{Key: key, Value: value})
	if p.places == nil && len(p.read) > 16 {
		p.places = make(map[string]int, 2*len(p.read))
		for at, pair := range p.read {
			p.places[pair.Key] = at
		}
	}
	return false
}

func (p *pairs) find(key string) (int, bool) {
	if p.places != nil {
		at, found := p.places[key]
		return at, found
	}
	for at := range p.read {
		if p.read[at].Key == key {
			return at, true
		}
	}
	return 0, false
}

// object is what was gathered, as an object: an empty one when nothing was.
func (p *pairs) object() yamltext.Ordered {
	if p.read == nil {
		return yamltext.Ordered{}
	}
	return p.read
}

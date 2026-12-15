package logicapps

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Unhandled is a fault the Python ldo raises as one of Python's own exceptions: Exception
// is its Python name (TypeError, ValueError, KeyError and so on) and Message what it
// says. Where the Python's evaluator catches one, calling a function, it becomes an
// EvaluationError saying which function could not take what. One that reaches a caller
// is one the Python does not catch: it stops there with a traceback ending in this
// error's text, so the same input is refused here in the same words.
type Unhandled struct {
	Exception string
	Message   string
}

func (u *Unhandled) Error() string {
	if u.Message == "" {
		return u.Exception
	}
	return u.Exception + ": " + u.Message
}

// raise is a Python exception with a formatted message.
func raise(exception, format string, args ...any) *Unhandled {
	if len(args) == 0 {
		return &Unhandled{Exception: exception, Message: format}
	}
	return &Unhandled{Exception: exception, Message: fmt.Sprintf(format, args...)}
}

// caught reports whether the evaluator catches the exception when a function raises it.
func (u *Unhandled) caught() bool {
	switch u.Exception {
	case "TypeError", "ValueError", "KeyError", "IndexError", "ZeroDivisionError":
		return true
	}
	return false
}

// longest is how many digits Python reads into a whole number before it refuses (its
// int_max_str_digits).
const longest = 4300

// toInt is int(...) as Python's builtin takes its arguments: none for 0, a number or
// text, or text and the base it is written in.
func toInt(arguments []any) (any, error) {
	switch len(arguments) {
	case 0:
		return new(big.Int), nil
	case 1:
		return intOf(arguments[0])
	case 2:
		return intInBase(arguments[0], arguments[1])
	}
	return nil, raise("TypeError", "int expected at most 2 arguments, got %d", len(arguments))
}

func intOf(found any) (any, error) {
	switch held := found.(type) {
	case bool:
		number, _ := asNumber(held)
		return number.whole, nil
	case *big.Int:
		return held, nil
	case *notNumber:
		return nil, raise("ValueError", "cannot convert float NaN to integer")
	case float64:
		if math.IsInf(held, 0) {
			return nil, raise("OverflowError", "cannot convert float infinity to integer")
		}
		whole, _ := new(big.Float).SetFloat64(math.Trunc(held)).Int(nil)
		return whole, nil
	case string:
		return parseInt(held, 10)
	}
	return nil, raise("TypeError", "int() argument must be a string, a bytes-like object or a real number, not '%s'", typeName(found))
}

func intInBase(found, base any) (any, error) {
	whole, ok := asIndex(base)
	if !ok {
		return nil, raise("TypeError", "'%s' object cannot be interpreted as an integer", typeName(base))
	}
	if !whole.IsInt64() || (whole.Int64() != 0 && whole.Int64() < 2) || whole.Int64() > 36 {
		return nil, raise("ValueError", "int() base must be >= 2 and <= 36, or 0")
	}
	text, ok := found.(string)
	if !ok {
		return nil, raise("TypeError", "int() can't convert non-string with explicit base")
	}
	return parseInt(text, int(whole.Int64()))
}

// asciiNumber is text as Python hands it to its number readers: ASCII as it is, any other
// white space a space, any other decimal digit 0 to 9, and anything else a "?" the text
// is cut off after, which no number holds.
func asciiNumber(text string) string {
	plain := true
	for index := 0; index < len(text); index++ {
		if text[index] >= 0x80 {
			plain = false
			break
		}
	}
	if plain {
		return text
	}
	var out strings.Builder
	for _, char := range text {
		digit, isDigit := decimalDigit(char)
		switch {
		case char < 127:
			out.WriteRune(char)
		case util.PythonSpace(char):
			out.WriteByte(' ')
		case isDigit:
			out.WriteByte(byte('0' + digit))
		default:
			out.WriteByte('?')
			return out.String()
		}
	}
	return out.String()
}

// isCSpace reports whether a byte is white space to C: what Python skips around a number.
func isCSpace(char byte) bool {
	return char == ' ' || (char >= '\t' && char <= '\r')
}

// digitValue is a character's value as a digit in bases up to 36, and 37 for none.
func digitValue(char byte) int {
	switch {
	case char >= '0' && char <= '9':
		return int(char - '0')
	case char >= 'a' && char <= 'z':
		return int(char-'a') + 10
	case char >= 'A' && char <= 'Z':
		return int(char-'A') + 10
	}
	return 37
}

// parseInt is int(text, base): white space around it, a sign, a prefix where the base has
// one (0x, 0o, 0b), then digits with single underscores between them. Base 0 reads the
// base from the prefix, as Python's own source is read.
func parseInt(text string, base int) (any, error) {
	buffer := asciiNumber(text)
	at := func(index int) byte { // a C string: past its end, and at a NUL, there is a NUL
		if index < len(buffer) {
			return buffer[index]
		}
		return 0
	}
	given := base // the base asked for is the one the fault names, even where a prefix gave another
	invalid := func() (any, error) {
		return nil, raise("ValueError", "invalid literal for int() with base %d: %s", given, firstRunes(util.PythonRepr(text), 200))
	}
	index := 0
	for at(index) != 0 && isCSpace(at(index)) {
		index++
	}
	negative := false
	if at(index) == '+' {
		index++
	} else if at(index) == '-' {
		index++
		negative = true
	}
	zeroOnly := false
	if base == 0 {
		switch {
		case at(index) != '0':
			base = 10
		case at(index+1) == 'x' || at(index+1) == 'X':
			base = 16
		case at(index+1) == 'o' || at(index+1) == 'O':
			base = 8
		case at(index+1) == 'b' || at(index+1) == 'B':
			base = 2
		default: // a C-style octal literal, which is not one; it may still be zero
			zeroOnly = true
			base = 10
		}
	}
	if at(index) == '0' && prefixFor(base, at(index+1)) {
		index += 2
		if at(index) == '_' { // one underscore is allowed here
			index++
		}
	}
	start := index
	if at(start) == '_' {
		return invalid()
	}
	var digits strings.Builder
	previous := byte(0)
	for digitValue(at(index)) < base || at(index) == '_' {
		if at(index) == '_' {
			if previous == '_' {
				return invalid()
			}
		} else {
			digits.WriteByte(at(index))
		}
		previous = at(index)
		index++
	}
	if previous == '_' || index == start {
		return invalid()
	}
	for at(index) != 0 && isCSpace(at(index)) {
		index++
	}
	if at(index) != 0 || index != len(buffer) {
		return invalid()
	}
	if base&(base-1) != 0 && digits.Len() > longest {
		return nil, raise("ValueError", "Exceeds the limit (%d digits) for integer string conversion: value has %d digits; "+
			"use sys.set_int_max_str_digits() to increase the limit", longest, digits.Len())
	}
	whole, _ := new(big.Int).SetString(digits.String(), base)
	if zeroOnly && whole.Sign() != 0 {
		return invalid()
	}
	if negative {
		whole.Neg(whole)
	}
	return whole, nil
}

// prefixFor reports whether letter, after a 0, is the prefix of a base that has one.
func prefixFor(base int, letter byte) bool {
	switch base {
	case 16:
		return letter == 'x' || letter == 'X'
	case 8:
		return letter == 'o' || letter == 'O'
	case 2:
		return letter == 'b' || letter == 'B'
	}
	return false
}

// firstRunes is the first count characters of text, or all of it.
func firstRunes(text string, count int) string {
	characters := []rune(text)
	if len(characters) <= count {
		return text
	}
	return string(characters[:count])
}

// toFloat is float(...) as Python's builtin takes its arguments: none for 0.0, or a
// number or text.
func toFloat(arguments []any) (any, error) {
	switch len(arguments) {
	case 0:
		return float64(0), nil
	case 1:
		return floatOf(arguments[0])
	}
	return nil, raise("TypeError", "float expected at most 1 argument, got %d", len(arguments))
}

func floatOf(found any) (any, error) {
	switch held := found.(type) {
	case bool, *big.Int:
		number, _ := asNumber(held)
		return wholeToFloat(number.whole)
	case float64, *notNumber:
		return held, nil // a float is itself: float() of a NaN is that NaN
	case string:
		return parseFloat(held)
	}
	return nil, raise("TypeError", "float() argument must be a string or a real number, not '%s'", typeName(found))
}

// parseFloat is float(text): white space around it, then a decimal number, inf, infinity
// or nan in any case, with single underscores allowed between digits.
func parseFloat(text string) (any, error) {
	invalid := func() (any, error) {
		return nil, raise("ValueError", "could not convert string to float: %s", util.PythonRepr(text))
	}
	buffer := asciiNumber(text)
	if strings.ContainsRune(buffer, 0) {
		return invalid()
	}
	if strings.Contains(buffer, "_") {
		cleaned, ok := withoutUnderscores(buffer)
		if !ok {
			return invalid()
		}
		buffer = cleaned
	}
	start, end := 0, len(buffer)
	for start < end && isCSpace(buffer[start]) {
		start++
	}
	if start == end {
		return invalid()
	}
	for start < end-1 && isCSpace(buffer[end-1]) {
		end--
	}
	number := buffer[start:end]
	if decimalEnd(number) == len(number) {
		parsed, _ := strconv.ParseFloat(number, 64) // out of range is an infinity or zero, as in Python
		return parsed, nil
	}
	if special, ok := infinityOrNaN(number); ok {
		return aFloat(special), nil
	}
	return invalid()
}

// withoutUnderscores is a number's text less its underscores, and whether each stood
// between two digits, the only place Python allows one.
func withoutUnderscores(text string) (string, bool) {
	var out strings.Builder
	previous := byte(0)
	for index := 0; index < len(text); index++ {
		char := text[index]
		isDigit := char >= '0' && char <= '9'
		if char == '_' {
			if previous < '0' || previous > '9' {
				return "", false
			}
		} else {
			out.WriteByte(char)
			if previous == '_' && !isDigit {
				return "", false
			}
		}
		previous = char
	}
	return out.String(), previous != '_'
}

// decimalEnd is how much of text is a decimal number as C's strtod reads one: a sign,
// digits with a point somewhere among them, then an exponent when its digits are there.
// It is 0 when no number starts the text.
func decimalEnd(text string) int {
	index := 0
	if index < len(text) && (text[index] == '+' || text[index] == '-') {
		index++
	}
	digits := 0
	for index < len(text) && text[index] >= '0' && text[index] <= '9' {
		index++
		digits++
	}
	if index < len(text) && text[index] == '.' {
		index++
		for index < len(text) && text[index] >= '0' && text[index] <= '9' {
			index++
			digits++
		}
	}
	if digits == 0 {
		return 0
	}
	if index < len(text) && (text[index] == 'e' || text[index] == 'E') {
		exponent := index + 1
		if exponent < len(text) && (text[exponent] == '+' || text[exponent] == '-') {
			exponent++
		}
		if exponent < len(text) && text[exponent] >= '0' && text[exponent] <= '9' {
			for exponent < len(text) && text[exponent] >= '0' && text[exponent] <= '9' {
				exponent++
			}
			index = exponent
		}
	}
	return index
}

// infinityOrNaN is text as an infinity or NaN, when it is all of one: inf, infinity or
// nan, in any case, with a sign.
func infinityOrNaN(text string) (float64, bool) {
	negative := strings.HasPrefix(text, "-")
	name := strings.ToLower(strings.TrimLeft(text[:min(1, len(text))], "+-") + text[min(1, len(text)):])
	switch name {
	case "inf", "infinity":
		if negative {
			return math.Inf(-1), true
		}
		return math.Inf(1), true
	case "nan":
		return math.NaN(), true
	}
	return 0, false
}

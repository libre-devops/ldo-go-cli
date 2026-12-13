package policy

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Values as the Python ldo works on them, where Go would differ: what is equal to what
// (Python's ==, where true is 1), how a value is written as text or quoted in a message,
// what is true, and white space. A document's values are in core/value's shape.

// object is a JSON object, its keys in the order written.
type object = yamltext.Ordered

// isSpace reports whether a character is white space to Python's str.isspace, strip and a
// regular expression's \s: the usual ones, the information separators U+001C to U+001F,
// and Unicode's spaces.
func isSpace(char rune) bool {
	switch {
	case char >= 0x09 && char <= 0x0d, char >= 0x1c && char <= 0x20, char == 0x85, char == 0xa0,
		char == 0x1680, char >= 0x2000 && char <= 0x200a, char == 0x2028, char == 0x2029,
		char == 0x202f, char == 0x205f, char == 0x3000:
		return true
	}
	return false
}

// strip is text.strip(): text without the white space at its ends.
func strip(text string) string {
	return strings.TrimFunc(text, isSpace)
}

// fold is text with its case folded away, to compare two texts in any case.
func fold(text string) string {
	return strings.ToLower(text)
}

// runeCount is len(text): how many characters it has.
func runeCount(text string) int { return utf8.RuneCountInString(text) }

// lookup is mapping[key] with key in any case, as Azure reads a property name: the key as
// written when it is there, else the first in any case; and whether there was one.
func lookup(mapping object, key string) (any, bool) {
	found, ok := keyOf(mapping, key)
	if !ok {
		return nil, false
	}
	return mapping.Get(found)
}

// keyOf is the key of mapping that is name, as written or else in any case.
func keyOf(mapping object, name string) (string, bool) {
	if mapping.Has(name) {
		return name, true
	}
	folded := fold(name)
	for _, pair := range mapping {
		if fold(pair.Key) == folded {
			return pair.Key, true
		}
	}
	return "", false
}

// has reports whether mapping has key, in any case.
func has(mapping object, key string) bool {
	_, ok := keyOf(mapping, key)
	return ok
}

// kind is what sort of value a value is, in Azure's words.
func kind(found any) string {
	switch found.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case string:
		return "a string"
	case []any:
		return "an array"
	}
	if value.IsNumber(found) {
		return "a number"
	}
	return "an object"
}

// shapes is the kinds of values, for a message: "a string, a number", or "nothing".
func shapes(values []any) string {
	if len(values) == 0 {
		return "nothing"
	}
	kinds := make([]string, len(values))
	for index, found := range values {
		kinds[index] = kind(found)
	}
	return strings.Join(kinds, ", ")
}

// isNumber reports whether a value is a number, which a boolean is not.
func isNumber(found any) bool { return value.IsNumber(found) }

// isWhole reports whether a value is a whole number, which a boolean is not.
func isWhole(found any) bool { return value.IsWhole(found) }

// whole is a whole number, as a document holds one.
func whole(number int64) json.Number { return value.Whole(number) }

// compareNumbers compares two numbers exactly, as Python does, a boolean being 0 or 1:
// -1, 0 or 1, and false when either is NaN, which no comparison holds for.
func compareNumbers(first, second any) (int, bool) {
	a, aok := exactNumber(first)
	b, bok := exactNumber(second)
	if !aok || !bok {
		return 0, false
	}
	return a.Cmp(b), true
}

// exactNumber is a number (or a boolean) as an exact big.Float, and false for NaN or for
// what is not a number.
func exactNumber(found any) (*big.Float, bool) {
	switch v := found.(type) {
	case bool:
		if v {
			return big.NewFloat(1), true
		}
		return big.NewFloat(0), true
	case float64:
		if math.IsNaN(v) {
			return nil, false
		}
		return big.NewFloat(v), true
	}
	if number, ok := value.Big(found); ok {
		return new(big.Float).SetInt(number), true
	}
	if float, ok := value.Float(found); ok && !math.IsNaN(float) {
		return big.NewFloat(float), true
	}
	return nil, false
}

// equal is Python's ==: numbers by value (true is 1, and 1 is 1.0), text exactly, lists
// item by item and objects key by key, with their keys exactly as written.
func equal(first, second any) bool {
	if first == nil || second == nil {
		return first == nil && second == nil
	}
	if numeric(first) || numeric(second) {
		if !numeric(first) || !numeric(second) {
			return false
		}
		order, ok := compareNumbers(first, second)
		return ok && order == 0
	}
	switch a := first.(type) {
	case string:
		b, ok := second.(string)
		return ok && a == b
	case []any:
		b, ok := second.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for index := range a {
			if !equal(a[index], b[index]) {
				return false
			}
		}
		return true
	case object:
		b, ok := second.(object)
		if !ok || len(a) != len(b) {
			return false
		}
		for _, pair := range a {
			other, found := b.Get(pair.Key)
			if !found || !equal(pair.Value, other) {
				return false
			}
		}
		return true
	}
	return false
}

// numeric reports whether a value is a number or a boolean, which Python compares as one.
func numeric(found any) bool {
	_, isBool := found.(bool)
	return isBool || isNumber(found)
}

// contained is Python's in for a list: whether any item is equal to found.
func contained(items []any, found any) bool {
	for _, item := range items {
		if equal(item, found) {
			return true
		}
	}
	return false
}

// truthy is Python's bool(): false for null, false, zero, empty text and empty containers.
func truthy(found any) bool {
	switch v := found.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case object:
		return len(v) > 0
	}
	if number, ok := exactNumber(found); ok {
		return number.Sign() != 0
	}
	return true
}

// asText is a value as template functions turn it into text: nothing for null, True or
// False, a whole float without its point, and an array or object as compact JSON.
func asText(found any) string {
	switch v := found.(type) {
	case nil:
		return ""
	case bool:
		if v {
			return "True"
		}
		return "False"
	case string:
		return v
	case float64:
		if !math.IsInf(v, 0) && !math.IsNaN(v) && v == math.Trunc(v) {
			integer, _ := big.NewFloat(v).Int(nil)
			return integer.String()
		}
		return pythonFloat(v)
	}
	if number, ok := value.Big(found); ok {
		return number.String()
	}
	if float, ok := value.Float(found); ok {
		return asText(float)
	}
	return compactJSON(found)
}

// compactJSON is a value as json.dumps(value, separators=(",", ":")) writes it.
func compactJSON(found any) string {
	return jsontext.Write(found, jsontext.Options{Compact: true, ASCII: true})
}

// pyStr is Python's str(): text as itself, anything else as repr writes it.
func pyStr(found any) string {
	if text, ok := found.(string); ok {
		return text
	}
	return pyRepr(found)
}

// pyRepr is a value as Python's repr writes it: 'text', 5, 1.5, True, None, [...], {...}.
func pyRepr(found any) string {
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
	case float64:
		return pythonFloat(v)
	case []any:
		items := make([]string, len(v))
		for index, item := range v {
			items[index] = pyRepr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case object:
		pairs := make([]string, len(v))
		for index, pair := range v {
			pairs[index] = util.PythonRepr(pair.Key) + ": " + pyRepr(pair.Value)
		}
		return "{" + strings.Join(pairs, ", ") + "}"
	}
	if number, ok := value.Big(found); ok {
		return number.String()
	}
	if float, ok := value.Float(found); ok {
		return pythonFloat(float)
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

// isLetter reports whether a character is a letter, as Python's str.isalpha says.
func isLetter(char rune) bool { return unicode.IsLetter(char) }

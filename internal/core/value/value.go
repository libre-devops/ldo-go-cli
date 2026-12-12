// Package value is the shape of a document read from JSON or YAML, so that what reads,
// checks, merges and writes documents agrees on it. It is what Python's json gives, type
// for type:
//
//	an object       yamltext.Ordered, its keys in the order written (a dict)
//	a list          []any (a list)
//	text            string (a str)
//	a whole number  json.Number holding decimal digits, however many: "12", "-3" (an int)
//	a float         float64, NaN and the infinities among them, which YAML can hold (a float)
//	true or false   bool
//	null            nil (None)
//
// A whole number and a float are different types, as they are in Python: 10 and 10.0 are
// written back differently, and YAML types them apart. Whole is a whole number from an
// int64, FromBig one from a big.Int, and Normal turns what encoding/json and
// yamltext.Decode give (a json.Number for every number, a map for an object) into this
// shape.
package value

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Object is an object: its keys in the order written.
type Object = yamltext.Ordered

// The kinds Kind gives.
const (
	KindObject  = "object"
	KindList    = "list"
	KindText    = "text"
	KindWhole   = "whole"
	KindFloat   = "float"
	KindBoolean = "boolean"
	KindNull    = "null"
)

// Kind is which of the seven kinds value is, and "" for anything a document cannot hold.
// A map is an object and a Go integer a whole number, so a literal in code is taken too.
func Kind(value any) string {
	switch v := value.(type) {
	case nil:
		return KindNull
	case bool:
		return KindBoolean
	case string:
		return KindText
	case yamltext.Ordered, map[string]any:
		return KindObject
	case []any:
		return KindList
	case float64:
		return KindFloat
	case int, int64:
		return KindWhole
	case json.Number:
		if isWholeText(v.String()) {
			return KindWhole
		}
		return KindFloat
	}
	return ""
}

// isWholeText reports whether a number, as JSON writes one, is a whole number: Python's
// json reads one with a point or an exponent as a float.
func isWholeText(text string) bool {
	return !strings.ContainsAny(text, ".eE")
}

// IsWhole reports whether value is a whole number (Python's int, which is not a bool).
func IsWhole(value any) bool { return Kind(value) == KindWhole }

// IsFloat reports whether value is a float.
func IsFloat(value any) bool { return Kind(value) == KindFloat }

// IsNumber reports whether value is a whole number or a float.
func IsNumber(value any) bool {
	kind := Kind(value)
	return kind == KindWhole || kind == KindFloat
}

// Whole is a whole number.
func Whole(number int64) json.Number {
	return json.Number(strconv.FormatInt(number, 10))
}

// FromBig is a whole number of any size.
func FromBig(number *big.Int) json.Number {
	return json.Number(number.String())
}

// Big is the value of a whole number, and whether value is one.
func Big(value any) (*big.Int, bool) {
	switch v := value.(type) {
	case int:
		return big.NewInt(int64(v)), true
	case int64:
		return big.NewInt(v), true
	case json.Number:
		if !isWholeText(v.String()) {
			return nil, false
		}
		return new(big.Int).SetString(v.String(), 10)
	}
	return nil, false
}

// Int is a whole number as an int, and whether value is one that fits.
func Int(value any) (int, bool) {
	number, ok := Big(value)
	if !ok || !number.IsInt64() {
		return 0, false
	}
	whole := number.Int64()
	if int64(int(whole)) != whole {
		return 0, false
	}
	return int(whole), true
}

// Float is a number as a float, as Python's float() gives it, and whether value is a
// number. A whole number too big for a float is an infinity.
func Float(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		parsed, err := strconv.ParseFloat(v.String(), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}

// Normal is value in this package's shape, all the way down: a map becomes an object with
// its keys sorted, a typed list a list, a Go integer a whole number, and a json.Number
// written with a point or an exponent the float it is (an infinity when it is too big, as
// Python's json reads it). A whole number loses a sign it does not need ("-0" is "0").
func Normal(value any) any {
	switch v := value.(type) {
	case yamltext.Ordered:
		object := make(yamltext.Ordered, len(v))
		for index, pair := range v {
			object[index] = yamltext.Pair{Key: pair.Key, Value: Normal(pair.Value)}
		}
		return object
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		object := make(yamltext.Ordered, len(keys))
		for index, key := range keys {
			object[index] = yamltext.Pair{Key: key, Value: Normal(v[key])}
		}
		return object
	case []any:
		list := make([]any, len(v))
		for index, item := range v {
			list[index] = Normal(item)
		}
		return list
	case []string:
		list := make([]any, len(v))
		for index, item := range v {
			list[index] = item
		}
		return list
	case int:
		return Whole(int64(v))
	case int64:
		return Whole(v)
	case json.Number:
		return normalNumber(v)
	}
	return value
}

func normalNumber(number json.Number) any {
	text := number.String()
	if isWholeText(text) {
		if whole, ok := new(big.Int).SetString(text, 10); ok {
			return FromBig(whole)
		}
		return number
	}
	parsed, err := strconv.ParseFloat(text, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return number
	}
	return parsed
}

// Same reports whether two values are the same as JSON would call them: numbers by value
// (1 and 1.0 are the same, and NaN is not itself), true never 1, lists item by item, and
// objects key by key whatever order their keys are in.
func Same(first, second any) bool {
	first, second = Normal(first), Normal(second)
	switch a := first.(type) {
	case nil:
		return second == nil
	case bool:
		b, ok := second.(bool)
		return ok && a == b
	case string:
		b, ok := second.(string)
		return ok && a == b
	case []any:
		b, ok := second.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for index := range a {
			if !Same(a[index], b[index]) {
				return false
			}
		}
		return true
	case yamltext.Ordered:
		b, ok := second.(yamltext.Ordered)
		if !ok || len(a) != len(b) {
			return false
		}
		for _, pair := range a {
			other, found := b.Get(pair.Key)
			if !found || !Same(pair.Value, other) {
				return false
			}
		}
		return true
	}
	return sameNumber(first, second)
}

// sameNumber compares two numbers by value, exactly, as Python's == does: two whole
// numbers however big, two floats as floats (NaN is not itself), and a whole number with a
// float without rounding either, so 9007199254740993 is not 9007199254740992.0 and no
// whole number is infinity.
func sameNumber(first, second any) bool {
	if !IsNumber(first) || !IsNumber(second) {
		return false
	}
	a, firstWhole := Big(first)
	b, secondWhole := Big(second)
	switch {
	case firstWhole && secondWhole:
		return a.Cmp(b) == 0
	case firstWhole:
		return wholeIsFloat(a, second)
	case secondWhole:
		return wholeIsFloat(b, first)
	}
	x, _ := Float(first)
	y, _ := Float(second)
	return x == y
}

// wholeIsFloat reports whether a whole number is exactly the float a number is.
func wholeIsFloat(whole *big.Int, number any) bool {
	float, _ := Float(number)
	if math.IsNaN(float) || math.IsInf(float, 0) {
		return false
	}
	return new(big.Float).SetInt(whole).Cmp(big.NewFloat(float)) == 0
}

// Path is where a value is inside a document: each step a key (a string) or the number of
// a list's item (an int), from the document down. Python's tuple of keys and indexes.
type Path []any

// With is the path one step further down, leaving this one as it was.
func (p Path) With(step any) Path {
	longer := make(Path, len(p), len(p)+1)
	copy(longer, p)
	return append(longer, step)
}

// Key is the path as text no other path gives, to key a map by it: a tuple is a key in
// Python, and a slice is not one in Go.
func (p Path) Key() string {
	var text strings.Builder
	for _, step := range p {
		switch v := step.(type) {
		case int:
			text.WriteString("#" + strconv.Itoa(v))
		case string:
			text.WriteString("$" + strconv.Itoa(len(v)) + ":" + v)
		}
		text.WriteByte('/')
	}
	return text.String()
}

// At is the value at path in document, and whether it is there: a negative number counts
// a list's items from its end, as Python's indexes do.
func At(document any, path Path) (any, bool) {
	current := document
	for _, step := range path {
		switch v := step.(type) {
		case string:
			object, ok := current.(yamltext.Ordered)
			if !ok {
				return nil, false
			}
			next, found := object.Get(v)
			if !found {
				return nil, false
			}
			current = next
		case int:
			list, ok := current.([]any)
			if !ok {
				return nil, false
			}
			if v < 0 {
				v += len(list)
			}
			if v < 0 || v >= len(list) {
				return nil, false
			}
			current = list[v]
		default:
			return nil, false
		}
	}
	return current, true
}

// Copy is value copied all the way down, so that changing the copy leaves value as it was
// (Python's copy.deepcopy).
func Copy(value any) any {
	switch v := value.(type) {
	case yamltext.Ordered:
		object := make(yamltext.Ordered, len(v))
		for index, pair := range v {
			object[index] = yamltext.Pair{Key: pair.Key, Value: Copy(pair.Value)}
		}
		return object
	case []any:
		list := make([]any, len(v))
		for index, item := range v {
			list[index] = Copy(item)
		}
		return list
	}
	return value
}

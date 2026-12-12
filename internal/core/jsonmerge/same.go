package jsonmerge

import (
	"encoding/json"
	"math"
	"math/big"
	"reflect"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The kinds of value JSON has, as Same tells them apart.
const (
	kindNull = iota
	kindBoolean
	kindNumber
	kindString
	kindArray
	kindObject
)

// Same reports whether two JSON values are equal as JSON sees it: numbers by value, true
// never 1, objects whatever their key order.
//
// Numbers are compared as Python compares them: exactly, so a whole number too big for a
// float to hold is not the float nearest to it (9007199254740993 is not
// 9007199254740992.0), no whole number is an infinity, and NaN is not even itself.
func Same(left, right any) bool {
	kind := kindOf(left)
	if kind != kindOf(right) {
		return false
	}
	switch kind {
	case kindObject:
		return sameObjects(left, right)
	case kindArray:
		return sameLists(left.([]any), right.([]any))
	case kindNumber:
		return sameNumbers(left, right)
	}
	return left == right
}

func kindOf(held any) int {
	switch held.(type) {
	case nil:
		return kindNull
	case bool:
		return kindBoolean
	case string:
		return kindString
	case []any:
		return kindArray
	}
	if value.IsNumber(held) {
		return kindNumber
	}
	return kindObject
}

// sameObjects compares two objects: the same keys, in any order, each with the same
// value. Anything else a document cannot hold is the same only as what equals it.
func sameObjects(left, right any) bool {
	first, firstIsObject := left.(yamltext.Ordered)
	second, secondIsObject := right.(yamltext.Ordered)
	if !firstIsObject || !secondIsObject {
		return reflect.DeepEqual(left, right)
	}
	if len(first) != len(second) {
		return false
	}
	for _, pair := range first {
		other, found := second.Get(pair.Key)
		if !found || !Same(pair.Value, other) {
			return false
		}
	}
	return true
}

func sameLists(left, right []any) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if !Same(left[index], right[index]) {
			return false
		}
	}
	return true
}

// sameNumbers compares two numbers by value, as Python's == does: two whole numbers
// exactly, however big, two floats as floats, and a whole number with a float exactly
// too, without rounding the whole number to a float first.
func sameNumbers(left, right any) bool {
	if first, ok := left.(json.Number); ok && first == right {
		return true
	}
	first, firstIsWhole := value.Big(left)
	second, secondIsWhole := value.Big(right)
	switch {
	case firstIsWhole && secondIsWhole:
		return first.Cmp(second) == 0
	case firstIsWhole:
		return wholeIsFloat(first, right)
	case secondIsWhole:
		return wholeIsFloat(second, left)
	}
	a, _ := value.Float(left)
	b, _ := value.Float(right)
	return a == b
}

// wholeIsFloat reports whether a whole number is the value of a float: only when the
// float is a whole number itself, and that one.
func wholeIsFloat(whole *big.Int, held any) bool {
	float, _ := value.Float(held)
	if math.IsNaN(float) || math.IsInf(float, 0) {
		return false
	}
	exact, accuracy := new(big.Float).SetFloat64(float).Int(nil)
	return accuracy == big.Exact && exact.Cmp(whole) == 0
}

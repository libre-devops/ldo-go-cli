package jsonschema

import (
	"math"
	"math/big"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Types and equality ----------------------------------------------------------------------

// admits reports whether the type name takes found: a whole number is a number, and a
// float with nothing after the point is a whole number, as JSON Schema counts them.
func admits(name string, found any) bool {
	switch name {
	case "integer":
		if value.IsWhole(found) {
			return true
		}
		float, isFloat := found.(float64)
		return isFloat && !math.IsInf(float, 0) && !math.IsNaN(float) && float == math.Trunc(float)
	case "number":
		return value.IsNumber(found)
	case "null":
		return found == nil
	case "boolean":
		_, isFlag := found.(bool)
		return isFlag
	case "string":
		_, isText := found.(string)
		return isText
	case "object":
		_, isMap := found.(yamltext.Ordered)
		return isMap
	case "array":
		return isList(found)
	}
	return false
}

// same is JSON's equality: true is not 1, 1 is 1.0, and a map's keys in any order.
func same(first, second any) bool {
	firstFlag, firstIsFlag := first.(bool)
	secondFlag, secondIsFlag := second.(bool)
	if firstIsFlag || secondIsFlag {
		return firstIsFlag && secondIsFlag && firstFlag == secondFlag
	}
	if value.IsNumber(first) && value.IsNumber(second) {
		order, ordered := compare(first, second)
		return ordered && order == 0
	}
	switch a := first.(type) {
	case nil:
		return second == nil
	case string:
		b, isText := second.(string)
		return isText && a == b
	case []any:
		b, list := second.([]any)
		if !list || len(a) != len(b) {
			return false
		}
		for index := range a {
			if !same(a[index], b[index]) {
				return false
			}
		}
		return true
	case yamltext.Ordered:
		b, isMap := second.(yamltext.Ordered)
		if !isMap || len(a) != len(b) {
			return false
		}
		for _, pair := range a {
			other, has := b.Get(pair.Key)
			if !has || !same(pair.Value, other) {
				return false
			}
		}
		return true
	}
	return false
}

// compare is how two numbers stand: below 0 when first is the lesser, 0 when they are
// equal, above 0 when it is the greater; and not ordered when either is not a number
// (NaN). A whole number and a float are compared exactly, as Python compares them, not
// as two floats: 9007199254740993 is more than 9007199254740992.0.
func compare(first, second any) (order int, ordered bool) {
	a, aWhole := value.Big(first)
	b, bWhole := value.Big(second)
	if aWhole && bWhole {
		return a.Cmp(b), true
	}
	if !aWhole && !bWhole {
		x, _ := value.Float(first)
		y, _ := value.Float(second)
		if math.IsNaN(x) || math.IsNaN(y) {
			return 0, false
		}
		switch {
		case x < y:
			return -1, true
		case x > y:
			return 1, true
		}
		return 0, true
	}
	if aWhole {
		float, _ := value.Float(second)
		order, ordered = wholeToFloat(a, float)
		return order, ordered
	}
	float, _ := value.Float(first)
	order, ordered = wholeToFloat(b, float)
	return -order, ordered
}

// wholeToFloat is how a whole number stands to a float, exactly.
func wholeToFloat(whole *big.Int, float float64) (order int, ordered bool) {
	switch {
	case math.IsNaN(float):
		return 0, false
	case math.IsInf(float, 1):
		return -1, true
	case math.IsInf(float, -1):
		return 1, true
	}
	return new(big.Float).SetInt(whole).Cmp(new(big.Float).SetFloat64(float)), true
}

// below reports whether found is less than limit.
func below(found, limit any) bool {
	order, ordered := compare(found, limit)
	return ordered && order < 0
}

// above reports whether found is more than limit.
func above(found, limit any) bool {
	order, ordered := compare(found, limit)
	return ordered && order > 0
}

// notAbove reports whether found is limit or less.
func notAbove(found, limit any) bool {
	order, ordered := compare(found, limit)
	return ordered && order <= 0
}

// notBelow reports whether found is limit or more.
func notBelow(found, limit any) bool {
	order, ordered := compare(found, limit)
	return ordered && order >= 0
}

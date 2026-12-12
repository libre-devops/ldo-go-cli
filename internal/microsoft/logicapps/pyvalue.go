package logicapps

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The values an expression works on, held as the Python ldo holds them, since what it
// gives for an expression is what Python's own operators give its values:
//
//	None      nil
//	a bool    bool
//	an int    *big.Int, never changed once made
//	a float   float64, or *notNumber when it is NaN
//	a str     string (counted and cut in characters, as Python does)
//	a list    *list: one list shared by everything holding it, as a Python list is, so an
//	          item appended to a variable is seen wherever that list went
//	a dict    *dict, never changed once made; a key is any value Python can hash, since
//	          setProperty() can make one of a number, true, false or null
//
// adopt turns a document's value (core/value's shape) into these, and plain turns one
// back. Everything between works on these alone.

// list is a Python list: held by pointer, so that everything holding it sees a change.
type list struct{ items []any }

// dict is a Python dict: keys in the order they were first set.
type dict struct {
	keys   []any
	values []any
}

func newList(items []any) *list {
	if items == nil {
		items = []any{}
	}
	return &list{items: items}
}

// find is where key is among the dict's keys, or -1. The key must be one Python can hash.
func (d *dict) find(key any) int {
	for index, held := range d.keys {
		if alike(held, key, 0) {
			return index
		}
	}
	return -1
}

// notNumber is a float that is not a number (NaN). No NaN equals another, or itself, but
// Python looks for an item in a list, and a key in a dict, by which object it is before
// it asks whether they are equal: so the NaN a list was given is found in it, union() of
// a list holding one with itself keeps one of it, and two NaNs made apart are two. A
// float64 cannot say which NaN it is, so each NaN made is one of these, and the same one
// wherever it is handed on.
type notNumber struct{ _ byte }

// readNaN is the NaN Python's json gives for every NaN it reads: one object, so each one
// read is the same as every other read.
var readNaN = &notNumber{}

// aFloat is a float as these values hold one: a NaN is a new notNumber.
func aFloat(number float64) any {
	if math.IsNaN(number) {
		return &notNumber{}
	}
	return number
}

// identical is left is right, where that says more than ==: the same NaN.
func identical(left, right any) bool {
	first, ok := left.(*notNumber)
	if !ok {
		return false
	}
	second, ok := right.(*notNumber)
	return ok && first == second
}

// alike is what Python asks of two items when it looks for one in a list or a dict, or
// compares two lists item by item: the same object, or equal ones.
func alike(left, right any, depth int) bool {
	return identical(left, right) || equalWithin(left, right, depth)
}

// get is the value at a text key, and whether it is there.
func (d *dict) get(key string) (any, bool) {
	if d == nil {
		return nil, false
	}
	for index, held := range d.keys {
		if text, ok := held.(string); ok && text == key {
			return d.values[index], true
		}
	}
	return nil, false
}

// with is a new dict holding key as value: in the place it has when it is there, at the
// end when it is new, as {**target, key: value} gives.
func (d *dict) with(key, held any) *dict {
	copied := &dict{keys: append([]any{}, d.keys...), values: append([]any{}, d.values...)}
	copied.set(key, held)
	return copied
}

// set puts key in a dict still being made.
func (d *dict) set(key, held any) {
	if index := d.find(key); index >= 0 {
		d.values[index] = held
		return
	}
	d.keys = append(d.keys, key)
	d.values = append(d.values, held)
}

// remove takes key out of a dict the evaluator keeps its own state in.
func (d *dict) remove(key any) {
	if index := d.find(key); index >= 0 {
		d.keys = append(d.keys[:index], d.keys[index+1:]...)
		d.values = append(d.values[:index], d.values[index+1:]...)
	}
}

// dictOf is value when it is a dict, else nil: fields.mapping, whose empty mapping a nil
// dict stands for.
func dictOf(found any) *dict {
	held, _ := found.(*dict)
	return held
}

// adopt is a document's value as the evaluator holds it. An object's repeated key keeps
// its first place and its last value, as Python's json reads one.
func adopt(found any) any {
	switch held := found.(type) {
	case yamltext.Ordered:
		object := &dict{}
		for _, pair := range held {
			object.set(pair.Key, adopt(pair.Value))
		}
		return object
	case map[string]any:
		keys := make([]string, 0, len(held))
		for key := range held {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		object := &dict{}
		for _, key := range keys {
			object.set(key, adopt(held[key]))
		}
		return object
	case []any:
		items := make([]any, len(held))
		for index, item := range held {
			items[index] = adopt(item)
		}
		return newList(items)
	case json.Number:
		return adoptNumber(held)
	case float64:
		if math.IsNaN(held) { // a document read by Python's json has its one NaN
			return readNaN
		}
	case int:
		return big.NewInt(int64(held))
	case int64:
		return big.NewInt(held)
	}
	return found
}

func adoptNumber(number json.Number) any {
	if whole, ok := value.Big(number); ok {
		return whole
	}
	parsed, err := strconv.ParseFloat(number.String(), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return number.String()
	}
	return parsed
}

// plain is one of the evaluator's values in core/value's shape, to hand back: a list as
// it stands now, and a dict's keys as JSON writes them. A number is handed back as a
// document holds one (see Parse): text, a float spelt as Python writes it (3.0, 1e+16),
// so that whatever writes the result writes what the Python writes; NaN and the
// infinities, which JSON has no number for, are float64. A list that holds itself (a
// variable appended to itself) cannot be written, which the Python finds when it writes
// the result: the same fault is given here.
func plain(found any) (any, error) {
	return plainWithin(found, map[any]bool{})
}

func plainWithin(found any, open map[any]bool) (any, error) {
	switch held := found.(type) {
	case *big.Int:
		return value.FromBig(held), nil
	case *notNumber:
		return math.NaN(), nil
	case float64:
		return floatsSpelt(held), nil
	case *list:
		if open[held] {
			return nil, circular()
		}
		open[held] = true
		defer delete(open, held)
		items := make([]any, len(held.items))
		for index, item := range held.items {
			converted, err := plainWithin(item, open)
			if err != nil {
				return nil, err
			}
			items[index] = converted
		}
		return items, nil
	case *dict:
		if open[held] {
			return nil, circular()
		}
		open[held] = true
		defer delete(open, held)
		object := make(yamltext.Ordered, len(held.keys))
		for index, key := range held.keys {
			converted, err := plainWithin(held.values[index], open)
			if err != nil {
				return nil, err
			}
			object[index] = yamltext.Pair{Key: keyText(key), Value: converted}
		}
		return object, nil
	}
	return found, nil
}

func circular() error { return raise("ValueError", "Circular reference detected") }

// keyText is a dict's key as Python's json writes it: text as it is, a number as itself,
// and true, false and null by their JSON names.
func keyText(key any) string {
	switch held := key.(type) {
	case string:
		return held
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(held)
	case float64:
		return jsontext.Float(held)
	case *notNumber:
		return "NaN"
	}
	return str(key)
}

// typeName is the name of a value's Python type, as Python's errors say it.
func typeName(found any) string {
	switch found.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case *big.Int:
		return "int"
	case float64, *notNumber:
		return "float"
	case string:
		return "str"
	case *list:
		return "list"
	case *dict:
		return "dict"
	}
	return fmt.Sprintf("%T", found)
}

// truthy is bool(value): false for None, false, zero and anything empty.
func truthy(found any) bool {
	switch held := found.(type) {
	case nil:
		return false
	case bool:
		return held
	case *big.Int:
		return held.Sign() != 0
	case float64:
		return held != 0
	case string:
		return held != ""
	case *list:
		return len(held.items) > 0
	case *dict:
		return len(held.keys) > 0
	}
	return true
}

// Writing a value as Python does ----------------------------------------------------------

// repr is repr(value): text in quotes, None, True and False, and a list or dict of them.
// A list met again inside itself is written [...], as Python writes one.
func repr(found any) string {
	var out strings.Builder
	writeRepr(&out, found, map[any]bool{}, true)
	return out.String()
}

// shown is str(value) for a check's message, where there is no error to give: a whole
// number too long for Python to write (see wholeText) is written out all the same.
func shown(found any) string {
	if text, ok := found.(string); ok {
		return text
	}
	var out strings.Builder
	writeRepr(&out, found, map[any]bool{}, false)
	return out.String()
}

func writeRepr(out *strings.Builder, found any, open map[any]bool, limited bool) {
	switch held := found.(type) {
	case nil:
		out.WriteString("None")
	case bool:
		if held {
			out.WriteString("True")
		} else {
			out.WriteString("False")
		}
	case *big.Int:
		if limited {
			out.WriteString(wholeText(held))
		} else {
			out.WriteString(held.String())
		}
	case float64:
		out.WriteString(floatRepr(held))
	case *notNumber:
		out.WriteString("nan")
	case string:
		out.WriteString(util.PythonRepr(held))
	case *list:
		if open[held] {
			out.WriteString("[...]")
			return
		}
		open[held] = true
		out.WriteString("[")
		for index, item := range held.items {
			if index > 0 {
				out.WriteString(", ")
			}
			writeRepr(out, item, open, limited)
		}
		out.WriteString("]")
		delete(open, held)
	case *dict:
		if open[held] {
			out.WriteString("{...}")
			return
		}
		open[held] = true
		out.WriteString("{")
		for index, key := range held.keys {
			if index > 0 {
				out.WriteString(", ")
			}
			writeRepr(out, key, open, limited)
			out.WriteString(": ")
			writeRepr(out, held.values[index], open, limited)
		}
		out.WriteString("}")
		delete(open, held)
	default:
		fmt.Fprint(out, found)
	}
}

// reprList is repr() of a list of these values.
func reprList(items []any) string { return repr(&list{items: items}) }

// reprNames is repr() of a list of names.
func reprNames(names []string) string {
	items := make([]any, len(names))
	for index, name := range names {
		items[index] = name
	}
	return reprList(items)
}

// str is str(value): text as it is, and anything else as repr writes it.
func str(found any) string {
	if text, ok := found.(string); ok {
		return text
	}
	return repr(found)
}

// floatRepr is a float as Python writes one: 1.0, 1e-07, inf, nan.
func floatRepr(number float64) string {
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

// Comparing -------------------------------------------------------------------------------

// thrown carries one of Python's exceptions out of a place too deep to hand an error back
// from: writing a value as text, or comparing two. rescue turns it back into the error.
type thrown struct{ err *Unhandled }

// rescue ends a panic that carries one of Python's exceptions, giving the exception as
// the error; any other panic goes on.
func rescue(err *error) {
	fault := recover()
	if fault == nil {
		return
	}
	carried, ok := fault.(thrown)
	if !ok {
		panic(fault)
	}
	*err = carried.err
}

// deepest is how far a comparison follows values nested in each other before it gives up,
// as Python does: only lists that hold themselves nest so deep.
const deepest = 900

func tooDeep() thrown {
	return thrown{raise("RecursionError", "maximum recursion depth exceeded in comparison")}
}

// wholeText is a whole number written out. Python refuses to write one of more than 4300
// digits, so this does too.
func wholeText(whole *big.Int) string {
	text := whole.String()
	if len(strings.TrimPrefix(text, "-")) > longest {
		panic(thrown{raise("ValueError", "Exceeds the limit (%d digits) for integer string conversion; "+
			"use sys.set_int_max_str_digits() to increase the limit", longest)})
	}
	return text
}

// equal is left == right: numbers by value (1, 1.0 and true are equal), text, lists item
// by item, and dicts key by key whatever their order.
func equal(left, right any) bool { return equalWithin(left, right, 0) }

func equalWithin(left, right any, depth int) bool {
	if depth > deepest {
		panic(tooDeep())
	}
	if first, second, ok := numbers(left, right); ok {
		order, comparable := first.compare(second)
		return comparable && order == 0
	}
	switch first := left.(type) {
	case nil:
		return right == nil
	case string:
		second, ok := right.(string)
		return ok && first == second
	case *list:
		second, ok := right.(*list)
		if !ok || len(first.items) != len(second.items) {
			return false
		}
		if first == second {
			return true
		}
		for index := range first.items {
			if !alike(first.items[index], second.items[index], depth+1) {
				return false
			}
		}
		return true
	case *dict:
		second, ok := right.(*dict)
		if !ok || len(first.keys) != len(second.keys) {
			return false
		}
		if first == second {
			return true
		}
		for index, key := range first.keys {
			at := second.find(key)
			if at < 0 || !alike(first.values[index], second.values[at], depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

// ordered is left < right, or with another of Python's ordering operators: numbers with
// numbers, text with text and lists with lists, and a TypeError for anything else.
func ordered(operator string, left, right any) (bool, error) {
	return orderedWithin(operator, left, right, 0)
}

func orderedWithin(operator string, left, right any, depth int) (bool, error) {
	if depth > deepest {
		panic(tooDeep())
	}
	if first, second, ok := numbers(left, right); ok {
		order, comparable := first.compare(second)
		return comparable && holds(operator, order), nil
	}
	switch first := left.(type) {
	case string:
		if second, ok := right.(string); ok {
			return holds(operator, strings.Compare(first, second)), nil
		}
	case *list:
		if second, ok := right.(*list); ok {
			return orderedLists(operator, first, second, depth)
		}
	}
	return false, raise("TypeError", "'%s' not supported between instances of '%s' and '%s'", operator, typeName(left), typeName(right))
}

// orderedLists orders two lists by their first items that differ, or by length.
func orderedLists(operator string, first, second *list, depth int) (bool, error) {
	index := 0
	for index < len(first.items) && index < len(second.items) {
		if !alike(first.items[index], second.items[index], depth+1) {
			break
		}
		index++
	}
	if index >= len(first.items) || index >= len(second.items) {
		return holds(operator, len(first.items)-len(second.items)), nil
	}
	return orderedWithin(operator, first.items[index], second.items[index], depth+1)
}

// holds reports whether an ordering (negative, zero or positive) meets the operator.
func holds(operator string, order int) bool {
	switch operator {
	case "<":
		return order < 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	}
	return order >= 0
}

// hashable is nil for a value Python can use as a dict's key, and the TypeError it raises
// for a list or dict.
func hashable(found any) error {
	switch found.(type) {
	case *list, *dict:
		return raise("TypeError", "unhashable type: '%s'", typeName(found))
	}
	return nil
}

// Numbers -----------------------------------------------------------------------------------

// number is an int (true and false among them, as 1 and 0) or a float.
type number struct {
	whole   *big.Int
	float   float64
	isFloat bool
}

// asNumber is value as a number, and whether it is one.
func asNumber(found any) (number, bool) {
	switch held := found.(type) {
	case bool:
		if held {
			return number{whole: big.NewInt(1)}, true
		}
		return number{whole: big.NewInt(0)}, true
	case *big.Int:
		return number{whole: held}, true
	case float64:
		return number{float: held, isFloat: true}, true
	case *notNumber:
		return number{float: math.NaN(), isFloat: true}, true
	}
	return number{}, false
}

// numbers is two values as numbers, and whether both are.
func numbers(left, right any) (number, number, bool) {
	first, ok := asNumber(left)
	if !ok {
		return number{}, number{}, false
	}
	second, ok := asNumber(right)
	return first, second, ok
}

// asIndex is value as a whole number, where Python takes one for an index: an int, or
// true or false.
func asIndex(found any) (*big.Int, bool) {
	held, ok := asNumber(found)
	if !ok || held.isFloat {
		return nil, false
	}
	return held.whole, true
}

// compare orders two numbers exactly, an int against a float too; comparable is false
// when either is NaN, which nothing equals or orders with.
func (n number) compare(other number) (order int, comparable bool) {
	switch {
	case !n.isFloat && !other.isFloat:
		return n.whole.Cmp(other.whole), true
	case n.isFloat && other.isFloat:
		return compareFloats(n.float, other.float)
	case n.isFloat:
		order, comparable = compareMixed(other.whole, n.float)
		return -order, comparable
	}
	return compareMixed(n.whole, other.float)
}

func compareFloats(first, second float64) (int, bool) {
	switch {
	case math.IsNaN(first) || math.IsNaN(second):
		return 0, false
	case first < second:
		return -1, true
	case first > second:
		return 1, true
	}
	return 0, true
}

// compareMixed orders an int against a float without rounding the int.
func compareMixed(whole *big.Int, float float64) (int, bool) {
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

// asFloat is the number as a float: an int too big for one is Python's OverflowError.
func (n number) asFloat() (float64, error) {
	if n.isFloat {
		return n.float, nil
	}
	return wholeToFloat(n.whole)
}

func wholeToFloat(whole *big.Int) (float64, error) {
	converted, _ := new(big.Float).SetInt(whole).Float64()
	if math.IsInf(converted, 0) {
		return 0, raise("OverflowError", "int too large to convert to float")
	}
	return converted, nil
}

// arithmetic is one of +, - and * on two numbers: ints stay ints, however big, and a
// float on either side makes a float.
func arithmetic(operator byte, first, second number) (any, error) {
	if !first.isFloat && !second.isFloat {
		result := new(big.Int)
		switch operator {
		case '+':
			return result.Add(first.whole, second.whole), nil
		case '-':
			return result.Sub(first.whole, second.whole), nil
		}
		return result.Mul(first.whole, second.whole), nil
	}
	left, err := first.asFloat()
	if err != nil {
		return nil, err
	}
	right, err := second.asFloat()
	if err != nil {
		return nil, err
	}
	switch operator {
	case '+':
		return aFloat(left + right), nil
	case '-':
		return aFloat(left - right), nil
	}
	return aFloat(left * right), nil
}

// add is left + right: numbers added, text or lists joined.
func add(left, right any) (any, error) {
	if first, second, ok := numbers(left, right); ok {
		return arithmetic('+', first, second)
	}
	switch first := left.(type) {
	case string:
		second, ok := right.(string)
		if !ok {
			return nil, raise("TypeError", `can only concatenate str (not "%s") to str`, typeName(right))
		}
		return first + second, nil
	case *list:
		second, ok := right.(*list)
		if !ok {
			return nil, raise("TypeError", `can only concatenate list (not "%s") to list`, typeName(right))
		}
		joined := make([]any, 0, len(first.items)+len(second.items))
		return newList(append(append(joined, first.items...), second.items...)), nil
	}
	return nil, unsupported("+", left, right)
}

// subtract is left - right, which only numbers have.
func subtract(left, right any) (any, error) {
	if first, second, ok := numbers(left, right); ok {
		return arithmetic('-', first, second)
	}
	return nil, unsupported("-", left, right)
}

// multiply is left * right: numbers multiplied, or text or a list repeated a whole number
// of times.
func multiply(left, right any) (any, error) {
	if first, second, ok := numbers(left, right); ok {
		return arithmetic('*', first, second)
	}
	if isSequence(left) {
		return repeated(left, right)
	}
	if isSequence(right) {
		return repeated(right, left)
	}
	return nil, unsupported("*", left, right)
}

func isSequence(found any) bool {
	switch found.(type) {
	case string, *list:
		return true
	}
	return false
}

// most is the longest text or list made here by repeating or counting. Python makes one
// as long as memory holds, and stops with a MemoryError past that; this stops sooner, so
// that a slip in a definition cannot take the machine down.
const most = 1 << 24

func repeated(sequence, count any) (any, error) {
	times, ok := asIndex(count)
	if !ok {
		return nil, raise("TypeError", "can't multiply sequence by non-int of type '%s'", typeName(count))
	}
	if !times.IsInt64() {
		return nil, raise("OverflowError", "cannot fit 'int' into an index-sized integer")
	}
	repeat := max(times.Int64(), 0)
	switch held := sequence.(type) {
	case string:
		if repeat > 0 && int64(len(held)) > most/repeat {
			return nil, raise("MemoryError", "")
		}
		return strings.Repeat(held, int(repeat)), nil
	case *list:
		if repeat > 0 && int64(len(held.items)) > most/repeat {
			return nil, raise("MemoryError", "")
		}
		items := make([]any, 0, len(held.items)*int(repeat))
		for range repeat {
			items = append(items, held.items...)
		}
		return newList(items), nil
	}
	return nil, unsupported("*", sequence, count)
}

func unsupported(operator string, left, right any) error {
	return raise("TypeError", "unsupported operand type(s) for %s: '%s' and '%s'", operator, typeName(left), typeName(right))
}

// Sequences ---------------------------------------------------------------------------------

// length is len(value): of text in characters, of a list or of a dict.
func length(found any) (int, error) {
	switch held := found.(type) {
	case string:
		return runeCount(held), nil
	case *list:
		return len(held.items), nil
	case *dict:
		return len(held.keys), nil
	}
	return 0, raise("TypeError", "object of type '%s' has no len()", typeName(found))
}

// iterate is what a for loop over value gives: a list's items, text's characters or a
// dict's keys.
func iterate(found any) ([]any, error) {
	switch held := found.(type) {
	case string:
		items := make([]any, 0, len(held))
		for _, char := range held {
			items = append(items, string(char))
		}
		return items, nil
	case *list:
		return held.items, nil
	case *dict:
		return held.keys, nil
	}
	return nil, raise("TypeError", "'%s' object is not iterable", typeName(found))
}

// within is item in container: text in text, an equal item in a list, or a key in a dict.
func within(item, container any) (bool, error) {
	switch held := container.(type) {
	case string:
		text, ok := item.(string)
		if !ok {
			return false, raise("TypeError", "'in <string>' requires string as left operand, not %s", typeName(item))
		}
		return strings.Contains(held, text), nil
	case *list:
		for _, member := range held.items {
			if alike(member, item, 0) {
				return true, nil
			}
		}
		return false, nil
	case *dict:
		if err := hashable(item); err != nil {
			return false, err
		}
		return held.find(item) >= 0, nil
	}
	return false, raise("TypeError", "argument of type '%s' is not iterable", typeName(container))
}

// slice is value[start:stop], either end None (nil) for the value's own: text and lists
// are cut as Python cuts them, an end before the start giving nothing.
func slice(found, start, stop any) (any, error) {
	switch held := found.(type) {
	case string:
		characters := []rune(held)
		from, to, err := sliceEnds(len(characters), start, stop)
		if err != nil {
			return nil, err
		}
		return string(characters[from:to]), nil
	case *list:
		from, to, err := sliceEnds(len(held.items), start, stop)
		if err != nil {
			return nil, err
		}
		return newList(append([]any{}, held.items[from:to]...)), nil
	case *dict:
		// A dict takes the slice for a key, which it never has.
		return nil, missingSlice(start, stop, nil)
	}
	return nil, raise("TypeError", "'%s' object is not subscriptable", typeName(found))
}

// missingSlice is the fault of asking a dict for a slice: a KeyError naming it, or a
// TypeError when one of its ends cannot be hashed.
func missingSlice(start, stop, step any) error {
	for _, end := range []any{start, stop, step} {
		if err := hashable(end); err != nil {
			return err
		}
	}
	return raise("KeyError", "slice(%s, %s, %s)", repr(start), repr(stop), repr(step))
}

// sliceEnds is where a slice of a sequence of length n starts and stops.
func sliceEnds(n int, start, stop any) (int, int, error) {
	from, err := sliceEnd(n, start, 0)
	if err != nil {
		return 0, 0, err
	}
	to, err := sliceEnd(n, stop, n)
	if err != nil {
		return 0, 0, err
	}
	return from, max(from, to), nil
}

// sliceEnd is one end of a slice: its own when None, counted from the end when negative,
// and kept within the sequence.
func sliceEnd(n int, end any, own int) (int, error) {
	if end == nil {
		return own, nil
	}
	whole, ok := asIndex(end)
	if !ok {
		return 0, raise("TypeError", "slice indices must be integers or None or have an __index__ method")
	}
	if whole.Sign() < 0 {
		whole = new(big.Int).Add(whole, big.NewInt(int64(n)))
		if whole.Sign() < 0 {
			return 0, nil
		}
	}
	if !whole.IsInt64() || whole.Int64() > int64(n) {
		return n, nil
	}
	return int(whole.Int64()), nil
}

// backwards is value[::-1]: text or a list from its end to its start.
func backwards(found any) (any, error) {
	switch held := found.(type) {
	case string:
		characters := []rune(held)
		for left, right := 0, len(characters)-1; left < right; left, right = left+1, right-1 {
			characters[left], characters[right] = characters[right], characters[left]
		}
		return string(characters), nil
	case *list:
		items := make([]any, len(held.items))
		for index, item := range held.items {
			items[len(items)-1-index] = item
		}
		return newList(items), nil
	case *dict:
		return nil, missingSlice(nil, nil, big.NewInt(-1))
	}
	return nil, raise("TypeError", "'%s' object is not subscriptable", typeName(found))
}

// subscript is value[key]: a dict's value, a list's item or one character of text.
func subscript(found, key any) (any, error) {
	switch held := found.(type) {
	case *dict:
		if err := hashable(key); err != nil {
			return nil, err
		}
		if at := held.find(key); at >= 0 {
			return held.values[at], nil
		}
		return nil, raise("KeyError", "%s", repr(key))
	case *list:
		at, err := position(key, len(held.items), "list indices must be integers or slices, not %s", "list index out of range")
		if err != nil {
			return nil, err
		}
		return held.items[at], nil
	case string:
		characters := []rune(held)
		at, err := position(key, len(characters), "string indices must be integers, not '%s'", "string index out of range")
		if err != nil {
			return nil, err
		}
		return string(characters[at]), nil
	}
	return nil, raise("TypeError", "'%s' object is not subscriptable", typeName(found))
}

// position is key as a place in a sequence of length n, counted from the end when
// negative.
func position(key any, n int, wrongType, outOfRange string) (int, error) {
	whole, ok := asIndex(key)
	if !ok {
		return 0, raise("TypeError", wrongType, typeName(key))
	}
	if !whole.IsInt64() {
		return 0, raise("IndexError", "cannot fit 'int' into an index-sized integer")
	}
	at := whole.Int64()
	if at < 0 {
		at += int64(n)
	}
	if at < 0 || at >= int64(n) {
		return 0, raise("IndexError", "%s", outOfRange)
	}
	return int(at), nil
}

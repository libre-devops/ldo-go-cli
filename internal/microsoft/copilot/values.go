package copilot

import (
	"encoding/json"
	"iter"

	"github.com/libre-devops/ldo-go-cli/internal/core/pytext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Reading a document that may hold anything: each gives a plain default for a value that is
// missing or of another type, since the schema or a rule of its own says that it is.

// at is object's value for key, and nil when it has none.
func at(object value.Object, key string) any {
	held, _ := object.Get(key)
	return held
}

// objectAt is object's value for key when it is a map, else an empty one.
func objectAt(object value.Object, key string) value.Object {
	return objectOf(at(object, key))
}

// objectOf is held when it is a map, else an empty one.
func objectOf(held any) value.Object {
	found, _ := held.(value.Object)
	return found
}

// listAt is object's value for key when it is a list, else an empty one.
func listAt(object value.Object, key string) []any {
	found, _ := at(object, key).([]any)
	return found
}

// textAt is object's value for key when it is text, and whether it is.
func textAt(object value.Object, key string) (string, bool) {
	text, isText := at(object, key).(string)
	return text, isText
}

// dig is the value under keys, one map inside another, and nil when there is none.
func dig(held any, keys ...string) any {
	for _, key := range keys {
		held = at(objectOf(held), key)
	}
	return held
}

// filled reports whether held is text with something but spaces in it.
func filled(held any) bool {
	text, isText := held.(string)
	return isText && util.PythonStrip(text) != ""
}

// empty reports whether held is nothing: null, false, a zero, or text, a list or a map with
// nothing in it.
func empty(held any) bool {
	switch v := held.(type) {
	case nil:
		return true
	case bool:
		return !v
	case string:
		return v == ""
	case json.Number, float64:
		number, _ := value.Float(v)
		return number == 0
	case []any:
		return len(v) == 0
	case yamltext.Ordered:
		return len(v) == 0
	}
	return false
}

// written is held as Python's str writes it: text as it is, and anything else as Repr has
// it.
func written(held any) string {
	if text, isText := held.(string); isText {
		return text
	}
	return pytext.Repr(held)
}

// have is whether list holds the text wanted.
func have(list []any, wanted string) bool {
	for _, item := range list {
		if item == any(wanted) {
			return true
		}
	}
	return false
}

// objectsAt is each map in the list object holds for key, with its number there: anything
// else in the list is passed over.
func objectsAt(object value.Object, key string) iter.Seq2[int, value.Object] {
	return func(yield func(int, value.Object) bool) {
		for number, item := range listAt(object, key) {
			if found, isObject := item.(value.Object); isObject && !yield(number, found) {
				return
			}
		}
	}
}

package jsontext

import (
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Expand is value with every string that holds a JSON object or array replaced by what
// it holds, however deep, and how many there were.
func Expand(value any) (any, int) {
	count := 0
	return expand(value, &count), count
}

func expand(value any, count *int) any {
	switch held := value.(type) {
	case yamltext.Ordered:
		object := make(yamltext.Ordered, len(held))
		for index, pair := range held {
			object[index] = yamltext.Pair{Key: pair.Key, Value: expand(pair.Value, count)}
		}
		return object
	case map[string]any:
		object := make(map[string]any, len(held))
		for key, item := range held {
			object[key] = expand(item, count)
		}
		return object
	case []any:
		list := make([]any, len(held))
		for index, item := range held {
			list[index] = expand(item, count)
		}
		return list
	case string:
		return expandString(held, count)
	}
	return value
}

func expandString(text string, count *int) any {
	stripped := []rune(strings.TrimFunc(text, isSpace))
	if !isBracketed(stripped) {
		return text
	}
	held, failed := loads(stripped, true)
	if failed != nil { // an ARM expression such as [concat(...)], or any other text
		return text
	}
	*count++
	return expand(held, count)
}

// isBracketed reports whether text starts and ends as an object or an array does.
func isBracketed(text []rune) bool {
	if len(text) < 2 {
		return false
	}
	first, last := text[0], text[len(text)-1]
	return (first == '{' && last == '}') || (first == '[' && last == ']')
}

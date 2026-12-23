// Package pytext is values and text as Python writes and splits them, for messages that are
// to read as the Python ldo's do.
package pytext

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Repr is a value in core/value's shape as Python's repr writes it: 'text', 5, 1.5, True,
// None.
func Repr(found any) string {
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
	case json.Number:
		return v.String()
	case float64:
		return float(v)
	case []any:
		items := make([]string, len(v))
		for index, item := range v {
			items[index] = Repr(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case yamltext.Ordered:
		pairs := make([]string, len(v))
		for index, pair := range v {
			pairs[index] = util.PythonRepr(pair.Key) + ": " + Repr(pair.Value)
		}
		return "{" + strings.Join(pairs, ", ") + "}"
	}
	return fmt.Sprint(found)
}

// float is a float as Python's repr writes it: as JSON has it, but for the three JSON has
// no word for.
func float(number float64) string {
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

// Lines is text's lines without their ends, as Python's str.splitlines gives them: ended
// by a line feed, a carriage return, the two together, or one of the characters Unicode
// ends a line with, and no empty line after the last end.
func Lines(text string) []string {
	lines := []string{}
	start := 0
	chars := []rune(text)
	for index := 0; index < len(chars); index++ {
		if !endsLine(chars[index]) {
			continue
		}
		lines = append(lines, string(chars[start:index]))
		if chars[index] == '\r' && index+1 < len(chars) && chars[index+1] == '\n' {
			index++
		}
		start = index + 1
	}
	if start < len(chars) {
		lines = append(lines, string(chars[start:]))
	}
	return lines
}

func endsLine(char rune) bool {
	switch char {
	case '\n', '\r', '\v', '\f', 0x1c, 0x1d, 0x1e, 0x85, 0x2028, 0x2029:
		return true
	}
	return false
}

// Grouped is a count with a comma between its thousands: 20,000.
func Grouped(count int) string {
	digits := strconv.Itoa(count)
	sign := ""
	if count < 0 {
		sign, digits = "-", digits[1:]
	}
	for at := len(digits) - 3; at > 0; at -= 3 {
		digits = digits[:at] + "," + digits[at:]
	}
	return sign + digits
}

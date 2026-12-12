package jsonschema

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// lineSpace is a run of spaces, tabs and line breaks: what a description's become one
// space of.
var lineSpace = regexp.MustCompile(`[ \t\r\n]+`)

// Problems --------------------------------------------------------------------------------

// problem is a problem at path, its message led by the path as a person would write it.
func problem(path value.Path, rule, message string, key bool, severity string) Problem {
	return Problem{
		Path: path, Key: key, Severity: severity, Rule: rule,
		Message: subject(path) + ": " + message,
	}
}

func notAllowed(path value.Path) Problem {
	return problem(path, "schema-not-allowed", "not allowed here", true, "error")
}

func deprecatedProblem(node yamltext.Ordered, path value.Path) Problem {
	return problem(path, "schema-deprecated", "is deprecated"+about(node), true, "warning")
}

func wrongType(node yamltext.Ordered, names []string, found any, path value.Path) Problem {
	words := make([]string, len(names))
	for index, name := range names {
		words[index] = typeWords[name]
	}
	message := "should be " + choices(words, "or") + ", but is " + what(found)
	return problem(path, "schema-type", message+about(node), false, "error")
}

func notOneOf(node yamltext.Ordered, allowed []any, found any, path value.Path) Problem {
	return notAChoice(allowed, found, path, "schema-enum", about(node))
}

// notAChoice is the problem of a value that is none of allowed, naming them (text listed
// in several cases once, as first listed), and the one meant when one is close.
func notAChoice(allowed []any, found any, path value.Path, rule, about string) Problem {
	if len(allowed) == 0 {
		return notAllowed(path)
	}
	close, meant := "", false
	if text, isText := found.(string); isText {
		names := []string{}
		for _, choice := range allowed {
			if name, isText := choice.(string); isText {
				names = append(names, name)
			}
		}
		close, meant = util.Closest(text, names)
	}
	allowed = once(allowed)
	var message string
	if len(allowed) == 1 {
		message = "should be " + shown(allowed[0]) + ", but is " + what(found)
	} else {
		listed := make([]string, len(allowed))
		for index, choice := range allowed {
			listed[index] = shown(choice)
		}
		message = shown(found) + " is not one of " + choices(listed, "or")
	}
	if meant {
		message += ": did you mean " + shown(close) + "?"
	}
	return problem(path, rule, message+about, false, "error")
}

// once is allowed without text that differs from text before it only by case.
func once(allowed []any) []any {
	kept := []any{}
	seen := map[string]bool{}
	for _, choice := range allowed {
		if text, isText := choice.(string); isText {
			lowered := util.ASCIILower(text)
			if seen[lowered] {
				continue
			}
			seen[lowered] = true
		}
		kept = append(kept, choice)
	}
	return kept
}

func missing(name string, schema any, path value.Path) Problem {
	described := ""
	if _, isMap := schema.(yamltext.Ordered); isMap {
		described = about(schema)
	}
	return problem(path, "schema-required", "has no "+name+", which it needs"+described, true, "error")
}

func unknownKey(key string, names, patterns []string, path value.Path) Problem {
	var told string
	if close, meant := util.Closest(key, names); meant {
		told = ": did you mean " + close + "?"
	} else {
		switch {
		case len(names) == 1:
			told = " (the only key here is " + names[0] + ")"
		case len(names) > 0:
			told = " (the keys here are " + choices(names, "and") + ")"
		case len(patterns) > 0:
			told = " (a key here must match " + choices(patterns, "or") + ")"
		default:
			told = " (no keys are allowed here)"
		}
	}
	return problem(path.With(key), "schema-unknown-key", "not a key here"+told, true, "error")
}

// size is what a map's keys or a list's items break of minProperties and maxProperties,
// or minItems and maxItems.
func size(node yamltext.Ordered, size int, noun, keyword string, path value.Path) []Problem {
	if least, has := node.Get("min" + keyword); has && fewer(size, least) {
		message := "is empty"
		if size != 0 {
			message = "has " + count(size, noun) + ", fewer than the " + digits(least) + " it needs"
		}
		return []Problem{problem(path, "schema-count", message+about(node), true, "error")}
	}
	if most, has := node.Get("max" + keyword); has && more(size, most) {
		message := "has " + count(size, noun) + ", more than the " + digits(most) + " it may have"
		return []Problem{problem(path, "schema-count", message+about(node), true, "error")}
	}
	return []Problem{}
}

func repeats(items []any, path value.Path) []Problem {
	found := []Problem{}
	for number, item := range items {
		for before := range number {
			if same(item, items[before]) {
				message := "the same as item " + strconv.Itoa(before) + " before it, where each item must differ"
				found = append(found, problem(path.With(number), "schema-unique", message, false, "error"))
				break
			}
		}
	}
	return found
}

// inRange is what a number breaks of the limits node sets it.
func inRange(node yamltext.Ordered, found any, path value.Path) []Problem {
	written := shown(found)
	broken := []string{}
	if limit, has := node.Get("minimum"); has && below(found, limit) {
		broken = append(broken, written+" is less than "+shown(limit))
	}
	if limit, has := node.Get("exclusiveMinimum"); has && notAbove(found, limit) {
		broken = append(broken, written+" is not more than "+shown(limit))
	}
	if limit, has := node.Get("maximum"); has && above(found, limit) {
		broken = append(broken, written+" is more than "+shown(limit))
	}
	if limit, has := node.Get("exclusiveMaximum"); has && notBelow(found, limit) {
		broken = append(broken, written+" is not less than "+shown(limit))
	}
	if divisor, has := node.Get("multipleOf"); has && !multiple(found, divisor) {
		broken = append(broken, written+" is not a multiple of "+digits(divisor))
	}
	problems := make([]Problem, len(broken))
	for index, message := range broken {
		problems[index] = problem(path, "schema-range", message+about(node), false, "error")
	}
	return problems
}

// multiple reports whether found is a multiple of divisor, a whole number above 0: a
// float is one only when it is a whole number that is.
func multiple(found, divisor any) bool {
	by, _ := value.Big(divisor)
	if by == nil || by.Sign() == 0 {
		return false
	}
	number, whole := value.Big(found)
	if !whole {
		float, _ := value.Float(found)
		if math.IsInf(float, 0) || math.IsNaN(float) || float != math.Trunc(float) {
			return false
		}
		number, _ = new(big.Float).SetFloat64(float).Int(nil)
	}
	return new(big.Int).Mod(number, by).Sign() == 0
}

// Values as messages show them ------------------------------------------------------------

// subject is the path to a value, written as the get commands read one.
func subject(path value.Path) string {
	if len(path) == 0 {
		return "the document"
	}
	written := ""
	for _, step := range path {
		switch found := step.(type) {
		case int:
			written += "[" + strconv.Itoa(found) + "]"
		case string:
			written = fieldpaths.KeyPath(written, found)
		}
	}
	return written
}

// shown is a value as YAML writes it, when it is a scalar on one line.
func shown(found any) string {
	switch held := found.(type) {
	case yamltext.Ordered:
		return "a map"
	case []any:
		return "a list"
	case string:
		if strings.Contains(held, "\n") {
			lines := strings.Count(held, "\n")
			if !strings.HasSuffix(held, "\n") {
				lines++
			}
			return "text of " + count(lines, "line")
		}
	}
	return strings.TrimRight(yamltext.Dumps(found, 2, nil), "\n")
}

// what is what a value is, for a message saying what it should have been.
func what(found any) string {
	if text, isText := found.(string); isText {
		if strings.Contains(text, "\n") {
			return shown(found)
		}
		return "the text " + shown(found)
	}
	if value.IsNumber(found) {
		return "the number " + shown(found)
	}
	return shown(found)
}

// about is the schema's own description of a value, to follow a message about it.
func about(node any) string {
	schema, _ := node.(yamltext.Ordered)
	held, _ := schema.Get("description")
	written, isText := held.(string)
	if !isText {
		return ""
	}
	text := lineSpace.ReplaceAllString(strings.Trim(written, " \t\r\n"), " ")
	text = strings.TrimSuffix(text, ".")
	if text == "" {
		return ""
	}
	return " (" + text + ")"
}

// choices is "a, b or c", or with "and".
func choices(items []string, word string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	last := len(items) - 1
	return strings.Join(items[:last], ", ") + " " + word + " " + items[last]
}

func count(number int, noun string) string {
	if number == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(number) + " " + noun + "s"
}

// digits is a whole number as Python's str writes one.
func digits(number any) string {
	return fmt.Sprint(number)
}

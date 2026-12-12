// Package fieldpaths is field paths: one way to name values inside JSON or YAML, for the
// get commands. It is the Python ldo's core.field_paths.
//
// alert.severity names a key inside a key, and a leading dot is allowed (.query), as jq
// writes it. alert.mitre[0] is an item of a list, counted from 0, and items[-1] the last.
// alert.mitre[].tactic is the tactic of every item; [] on an object takes every value. A
// key a plain name cannot spell goes in brackets and quotes: ["@odata.context"],
// ['display name']. A path of . alone is the whole document.
//
//	steps, err := fieldpaths.Parse("alert.mitre[].tactic")
//	matches, err := fieldpaths.Resolve(document, steps)
//	for _, match := range matches {
//		fmt.Println(match.Path, match.Value)
//	}
//
// A document is in core/value's shape: an object is a yamltext.Ordered, a list a []any.
// The cases in fakes/sharedcases' paths.json are the contract this, the Python ldo and
// LibreDevOpsHelpers' Get-LdoJsonValue all meet.
package fieldpaths

import (
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Syntax is how a path is written: the hint a path that cannot be read comes with.
const Syntax = "write a path as alert.severity, items[0], items[-1] (the last), items[].name (every " +
	`item), or ["key.with.dots"] for a key a plain name cannot spell; . is the whole document`

// keysShown is how many of an object's keys a hint names before it stops.
const keysShown = 20

// The kinds of step: every item is the zero value, as Python's Step() is.
const (
	everyStep = iota
	keyStep
	indexStep
)

// Step is one step of a path: a key (Key), an item by its number (Index), or every item
// (Every, which the zero Step is too). Two steps are the same step when == says so.
type Step struct {
	kind int
	key  string
	// index is the item's number as Python writes an int. It is text because a path can
	// hold a number too big for an int, which is written back as it was and names no
	// item.
	index string
}

// Key is the step to a key of an object.
func Key(key string) Step {
	return Step{kind: keyStep, key: key}
}

// Index is the step to an item of a list by its number: from 0, or from -1 back from the
// last.
func Index(index int) Step {
	return Step{kind: indexStep, index: strconv.Itoa(index)}
}

// Every is the step to every item of a list, or every value of an object.
func Every() Step {
	return Step{}
}

// Match is a value a path found, and the path that names it alone: alert.mitre[1].tactic
// for one item of alert.mitre[].tactic.
type Match struct {
	Path  string
	Value any
}

// Parse is the steps path takes, none for the whole document. An Input error says where
// it cannot be read, counting characters from 1.
func Parse(path string) ([]Step, error) {
	steps := []Step{}
	if strings.TrimFunc(path, isSpace) == "." {
		return steps, nil
	}
	text := []rune(path)
	position := 0
	for position < len(text) {
		found, ok := readPart(text, position)
		if !ok || (len(steps) > 0 && found.name && !found.dot) {
			return nil, errs.Inputf(
				"cannot read the field path %s at character %d", util.PythonRepr(path), position+1,
			).WithHint("%s", Syntax)
		}
		steps = append(steps, found.step)
		position = found.end
	}
	if len(steps) == 0 {
		return nil, errs.Inputf("the field path is empty").WithHint("%s", Syntax)
	}
	return steps, nil
}

// Resolve is every value steps reach in data, in order. Where [] fans out, an item
// without the rest of the path is passed over; a NotFound error says when nothing at all
// is there, and its hint what is. Each value is the document's own, not a copy.
func Resolve(data any, steps []Step) ([]Match, error) {
	found := []Match{{Path: "", Value: data}}
	for number, step := range steps {
		following := []Match{}
		for _, current := range found {
			following = append(following, take(current, step)...)
		}
		if len(following) == 0 {
			return nil, errs.NotFoundf("nothing at %s", Display(steps[:number+1])).
				WithHint("%s", whatIsThere(found[0]))
		}
		found = following
	}
	for index := range found {
		if found[index].Path == "" {
			found[index].Path = "."
		}
	}
	return found, nil
}

// Display is steps written as a path, the way Parse reads it.
func Display(steps []Step) string {
	path := ""
	for _, step := range steps {
		switch step.kind {
		case keyStep:
			path = KeyPath(path, step.key)
		case indexStep:
			path += "[" + step.index + "]"
		default:
			path += "[]"
		}
	}
	if path == "" {
		return "."
	}
	return path
}

// KeyPath is path followed by key: alert.severity, or alert["odd.key"] for a key a plain
// name cannot spell. An empty path is the top of the document.
func KeyPath(path, key string) string {
	if isPlainKey(key) {
		if path == "" {
			return key
		}
		return path + "." + key
	}
	escaped := strings.ReplaceAll(strings.ReplaceAll(key, `\`, `\\`), `"`, `\"`)
	return path + `["` + escaped + `"]`
}

// take is what one step reaches from one match: nothing when the value there is not of
// the kind the step wants, or has no such key or item.
func take(current Match, step Step) []Match {
	switch step.kind {
	case keyStep:
		return takeKey(current, step.key)
	case indexStep:
		return takeIndex(current, step.index)
	}
	return takeEvery(current)
}

func takeKey(current Match, key string) []Match {
	object, ok := current.Value.(yamltext.Ordered)
	if !ok {
		return nil
	}
	held, found := object.Get(key)
	if !found {
		return nil
	}
	return []Match{{Path: KeyPath(current.Path, key), Value: held}}
}

func takeIndex(current Match, index string) []Match {
	list, ok := current.Value.([]any)
	if !ok {
		return nil
	}
	position, found := itemAt(index, len(list))
	if !found {
		return nil
	}
	return []Match{{Path: itemPath(current.Path, position), Value: list[position]}}
}

// itemAt is where the item numbered index is in a list of length items, and whether it is
// there: a negative number counts from the end, as Python's does. A number too big for an
// int names no item of any list.
func itemAt(index string, length int) (int, bool) {
	number, err := strconv.Atoi(index)
	if err != nil || number < -length || number >= length {
		return 0, false
	}
	if number < 0 {
		number += length
	}
	return number, true
}

func takeEvery(current Match) []Match {
	switch held := current.Value.(type) {
	case []any:
		matches := make([]Match, len(held))
		for number, item := range held {
			matches[number] = Match{Path: itemPath(current.Path, number), Value: item}
		}
		return matches
	case yamltext.Ordered:
		matches := make([]Match, len(held))
		for number, pair := range held {
			matches[number] = Match{Path: KeyPath(current.Path, pair.Key), Value: pair.Value}
		}
		return matches
	}
	return nil
}

func itemPath(path string, position int) string {
	return path + "[" + strconv.Itoa(position) + "]"
}

// whatIsThere says what the value a path stopped at is: the hint of a path that finds
// nothing.
func whatIsThere(match Match) string {
	where := "the document is"
	if match.Path != "" {
		where = match.Path + " is"
	}
	switch held := match.Value.(type) {
	case yamltext.Ordered:
		if len(held) == 0 {
			return where + " an empty object"
		}
		return where + " an object with: " + keysThere(held.Keys())
	case []any:
		if len(held) == 0 {
			return where + " an empty list"
		}
		return where + " a list of " + strconv.Itoa(len(held)) + ": [0] to [" +
			strconv.Itoa(len(held)-1) + "], or [] for each"
	}
	return where + " " + kind(match.Value) + ", with no keys or items"
}

// keysThere names an object's keys, each as a path writes it, and counts those past the
// first keysShown.
func keysThere(keys []string) string {
	shown := make([]string, 0, keysShown)
	for _, key := range keys {
		if len(shown) == keysShown {
			break
		}
		shown = append(shown, KeyPath("", key))
	}
	named := strings.Join(shown, ", ")
	if len(keys) > keysShown {
		named += " and " + strconv.Itoa(len(keys)-keysShown) + " more"
	}
	return named
}

// kind names what a value with no keys or items is.
func kind(held any) string {
	if held == nil {
		return "null"
	}
	if _, boolean := held.(bool); boolean {
		return "true or false"
	}
	if value.IsNumber(held) {
		return "a number"
	}
	return "a string"
}

// Package jsonmerge merges JSON documents: a deep merge, or a merge patch (RFC 7396, which
// replaced RFC 7386 with the same rules). It is the Python ldo's core.json_merge.
//
// The documents apply left to right, the first being the base. A deep merge, the default,
// has later documents win: an object meeting an object merges key by key, all the way
// down, and anything else is replaced: a list whole (unless Lists says otherwise), a value
// of another type, and null, which sets null. A merge patch is the RFC's algorithm
// exactly: null deletes a key, lists are always replaced, and a patch that is not an
// object replaces the document.
//
// Either way keys are case-sensitive, as JSON's are; the base's keys keep their order and
// new keys follow in the order they come. Numbers are equal by value (1 and 1.0), and
// true is never 1. Strict refuses a key a later document adds that the document so far
// has not got, or deletes when it is not there: a misspelt key in an overlay otherwise
// adds itself quietly, and the override it meant never happens.
//
// Every change is a Change: where (a path, as core/fieldpaths writes it), what (added,
// changed or removed), from what, to what, and which document made it.
//
//	lists, err := jsonmerge.ParseLists("by-key=name")
//	merged, err := jsonmerge.Merge([]any{base, prod}, jsonmerge.Options{Lists: lists, Strict: true})
//	merged.Document
//	for _, change := range merged.Changes {
//		fmt.Println(change.Path, change.Kind, change.Before, change.After, change.Document)
//	}
//
// A document is in core/value's shape: an object is a yamltext.Ordered, a list a []any, a
// whole number a json.Number and a float a float64. The documents given are never
// changed. What a merge leaves as it was is the document's own, not a copy, as the
// Python's is: the result, and the changes, hold values the documents hold too.
//
// The cases in fakes/sharedcases' merge.json are the contract this, the Python ldo and
// LibreDevOpsHelpers' Merge-LdoJson all meet.
package jsonmerge

import (
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The kinds of change a Change can be.
const (
	Added   = "added"
	Changed = "changed"
	Removed = "removed"
)

// Change is one thing a document changed: Kind is Added (Before is nil), Changed, or
// Removed (After is nil). Document counts from 1, the base.
type Change struct {
	Path     string
	Kind     string
	Before   any
	After    any
	Document int
}

// Merged is the merged document, and every change each document after the base made to
// it, in order.
type Merged struct {
	Document any
	Changes  []Change
}

// Options is how documents are merged: deeply, replacing lists and letting new keys in,
// unless it says otherwise.
type Options struct {
	// Patch merges as a merge patch (RFC 7396), where null deletes a key.
	Patch bool
	// Lists is what a deep merge does when a list meets a list.
	Lists Lists
	// Strict refuses a key a later document adds, or deletes, that the document so far
	// has not got.
	Strict bool
}

// StrictMergeError is keys a later document adds, or deletes, that the document so far
// has not got. It is an Input error, which errs.As and errs.Is find in it.
type StrictMergeError struct {
	// Unknown lists the keys, as changes.
	Unknown []Change
	err     *errs.Error
}

func newStrictMergeError(unknown []Change) *StrictMergeError {
	paths := make([]string, len(unknown))
	for index, change := range unknown {
		paths[index] = change.Path + " (document " + strconv.Itoa(change.Document) + ")"
	}
	err := errs.Inputf("%d key(s) the documents before had not got: %s", len(unknown), strings.Join(paths, ", ")).
		WithHint("check them for spelling, or merge without strict to let them in")
	return &StrictMergeError{Unknown: unknown, err: err}
}

func (e *StrictMergeError) Error() string { return e.err.Error() }

// Unwrap is the Input error inside, with the message and the hint.
func (e *StrictMergeError) Unwrap() error { return e.err }

// Merge is documents merged left to right, deeply or (with Patch) as RFC 7396 says.
//
// It gives a StrictMergeError under Strict for a key nothing before had, and an Input
// error for no documents, or lists given a mode alongside Patch.
func Merge(documents []any, options Options) (Merged, error) {
	if len(documents) == 0 {
		return Merged{}, errs.Inputf("there is nothing to merge")
	}
	if options.Patch && options.Lists.mode != replaceLists {
		return Merged{}, errs.Inputf(
			"a merge patch always replaces lists, so lists cannot be merged by %s", options.Lists.Mode(),
		).WithHint("leave the list mode out, or use a deep merge")
	}
	merging := &merger{lists: options.Lists, changes: []Change{}}
	result := documents[0]
	for index, document := range documents[1:] {
		merging.document = index + 2
		if options.Patch {
			result = merging.patch(result, document, "")
		} else {
			result = merging.deep(result, document, "")
		}
	}
	if options.Strict && len(merging.unknown) > 0 {
		return Merged{}, newStrictMergeError(merging.unknown)
	}
	return Merged{Document: result, Changes: merging.changes}, nil
}

// merger is one merge's state: the document being applied, and what it changed.
type merger struct {
	lists    Lists
	document int
	changes  []Change
	unknown  []Change
}

// deep is value merged into target: objects key by key, anything else replaced.
func (m *merger) deep(target, value any, path string) any {
	targetObject, targetIsObject := target.(yamltext.Ordered)
	valueObject, valueIsObject := value.(yamltext.Ordered)
	if targetIsObject && valueIsObject {
		result := copyOf(targetObject, len(valueObject))
		for _, pair := range valueObject {
			where := fieldpaths.KeyPath(path, pair.Key)
			if position := positionOf(result, pair.Key); position >= 0 {
				result[position].Value = m.deep(result[position].Value, pair.Value, where)
			} else {
				m.added(where, pair.Value)
				result = append(result, pair)
			}
		}
		return result
	}
	targetList, targetIsList := target.([]any)
	valueList, valueIsList := value.([]any)
	if targetIsList && valueIsList && m.lists.mode != replaceLists {
		return m.mergeLists(targetList, valueList, path)
	}
	return m.replaced(target, value, path)
}

// patch is value applied to target as a merge patch (RFC 7396, section 2).
func (m *merger) patch(target, value any, path string) any {
	valueObject, valueIsObject := value.(yamltext.Ordered)
	if !valueIsObject {
		return m.replaced(target, value, path)
	}
	targetObject, targetIsObject := target.(yamltext.Ordered)
	if !targetIsObject {
		return m.replaced(target, withoutNulls(valueObject), path)
	}
	result := copyOf(targetObject, len(valueObject))
	for _, pair := range valueObject {
		where := fieldpaths.KeyPath(path, pair.Key)
		position := positionOf(result, pair.Key)
		switch {
		case pair.Value == nil:
			result = m.removed(result, position, where)
		case position >= 0:
			result[position].Value = m.patch(result[position].Value, pair.Value, where)
		default:
			cleaned := withoutNulls(pair.Value)
			result = append(result, yamltext.Pair{Key: pair.Key, Value: cleaned})
			m.added(where, cleaned)
		}
	}
	return result
}

// mergeLists is value merged into target as the list mode says, which is not to replace
// it.
func (m *merger) mergeLists(target, value []any, path string) []any {
	if m.lists.mode == byKeyLists {
		return m.byKey(target, value, path)
	}
	result := make([]any, len(target), len(target)+len(value))
	copy(result, target)
	for _, item := range value {
		if m.lists.mode == appendLists || !holds(result, item) {
			result = append(result, item)
		}
	}
	if len(result) != len(target) {
		m.record(path, Changed, target, result)
	}
	return result
}

// holds reports whether one of items is the same value as item.
func holds(items []any, item any) bool {
	for _, kept := range items {
		if Same(item, kept) {
			return true
		}
	}
	return false
}

// byKey is value merged into target item by item: an object whose key field matches one
// already there merges into it, and any other item is added at the end.
func (m *merger) byKey(target, value []any, path string) []any {
	result := make([]any, len(target), len(target)+len(value))
	copy(result, target)
	for _, item := range value {
		position := m.match(result, item)
		if position < 0 {
			m.record(itemPath(path, len(result)), Added, nil, item)
			result = append(result, item)
		} else {
			result[position] = m.deep(result[position], item, itemPath(path, position))
		}
	}
	return result
}

// match is where an object with the same key field as item is in items, and -1 when it is
// nowhere.
func (m *merger) match(items []any, item any) int {
	wanted, found := field(item, m.lists.key)
	if !found {
		return -1
	}
	for position, existing := range items {
		if held, there := field(existing, m.lists.key); there && Same(held, wanted) {
			return position
		}
	}
	return -1
}

// field is what an item holds under key, and whether it is an object that has the key.
func field(item any, key string) (any, bool) {
	object, ok := item.(yamltext.Ordered)
	if !ok {
		return nil, false
	}
	return object.Get(key)
}

// replaced is value in the place of target, unless they are the same value: an equal
// value (1.0 for 1) changes nothing, so the document keeps its own spelling.
func (m *merger) replaced(target, value any, path string) any {
	if Same(target, value) {
		return target
	}
	m.record(path, Changed, target, value)
	return value
}

func (m *merger) added(path string, value any) {
	m.unknown = append(m.unknown, m.record(path, Added, nil, value))
}

// removed is target without the key at position: a key that is not there (position -1)
// is one the documents before had not got.
func (m *merger) removed(target yamltext.Ordered, position int, path string) yamltext.Ordered {
	if position < 0 {
		m.unknown = append(m.unknown, Change{Path: path, Kind: Removed, Document: m.document})
		return target
	}
	m.record(path, Removed, target[position].Value, nil)
	// target is the merge's own copy, so its pairs can be moved up where they are.
	return append(target[:position], target[position+1:]...)
}

func (m *merger) record(path, kind string, before, after any) Change {
	if path == "" {
		path = "."
	}
	change := Change{Path: path, Kind: kind, Before: before, After: after, Document: m.document}
	m.changes = append(m.changes, change)
	return change
}

// withoutNulls is what a merge patch makes of value where there was nothing: an object
// loses its null members, however deep (RFC 7396 applies it to an empty object).
func withoutNulls(value any) any {
	object, ok := value.(yamltext.Ordered)
	if !ok {
		return value
	}
	cleaned := make(yamltext.Ordered, 0, len(object))
	for _, pair := range object {
		if pair.Value != nil {
			cleaned = append(cleaned, yamltext.Pair{Key: pair.Key, Value: withoutNulls(pair.Value)})
		}
	}
	return cleaned
}

// copyOf is an object's pairs in an object of its own, with room for more keys: what is
// then set in it or added to it leaves the object it came from as it was.
func copyOf(object yamltext.Ordered, more int) yamltext.Ordered {
	copied := make(yamltext.Ordered, len(object), len(object)+more)
	copy(copied, object)
	return copied
}

// positionOf is where key is in object, and -1 when it is not there.
func positionOf(object yamltext.Ordered, key string) int {
	for position, pair := range object {
		if pair.Key == key {
			return position
		}
	}
	return -1
}

func itemPath(path string, position int) string {
	return path + "[" + strconv.Itoa(position) + "]"
}

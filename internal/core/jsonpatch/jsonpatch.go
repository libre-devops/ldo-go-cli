// Package jsonpatch is JSON Patch (RFC 6902): a list of changes to a JSON document, each
// an op (add, remove, replace, move, copy or test) at a path written as a JSON Pointer
// (RFC 6901), applied in order, all or nothing. It is the Python ldo's core.json_patch.
//
//	changed, err := jsonpatch.Apply(document, patch)
//
// A document, and a patch, is in core/value's shape: an object is a yamltext.Ordered, a
// list a []any, a whole number a json.Number and a float a float64. A patch read from
// [{"op": "add", "path": "/tags/-", "value": "x"}] is a list of one object.
//
// The cases it must meet, with the Python ldo and LibreDevOpsHelpers'
// Invoke-LdoJsonPatch, are fakes/sharedcases' json-patch.json.
package jsonpatch

import (
	"slices"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsonmerge"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// ops is the ops a change can have, in the order a refusal names them.
var ops = []string{"add", "remove", "replace", "move", "copy", "test"}

const hint = `a JSON Patch is a list of changes such as {"op": "add", "path": "/a", "value": 1}`

// Apply is document with every change in patch made, in order, as a new document:
// document itself is left as it was, and so is patch, of which the new document holds
// copies. An Input error names the first change that cannot be made (counting from 1),
// and why; then no change is made at all.
func Apply(document, patch any) (any, error) {
	changes, ok := patch.([]any)
	if !ok {
		return nil, errs.Inputf("cannot apply the patch: it is not a list of changes").WithHint("%s", hint)
	}
	changed := value.Copy(document)
	for index, given := range changes {
		checked, err := newChange(given, index+1)
		if err != nil {
			return nil, err
		}
		changed, err = checked.made(changed)
		if err != nil {
			return nil, err
		}
	}
	return changed, nil
}

// change is one change of a patch, checked, to be made to a document.
type change struct {
	number int
	op     string
	path   []string
	source []string
	value  any
}

// newChange is the change given, numbered from 1, or why it is no change.
func newChange(given any, number int) (*change, error) {
	checked := &change{number: number}
	fields, ok := given.(yamltext.Ordered)
	if !ok {
		return nil, checked.refuse("it is not a map")
	}
	named, _ := fields.Get("op")
	op, _ := named.(string)
	if !slices.Contains(ops, op) {
		return nil, checked.refuse("its op is not one of " + strings.Join(ops, ", "))
	}
	checked.op = op
	var err error
	if checked.path, err = checked.pointer(fields, "path"); err != nil {
		return nil, err
	}
	if op == "move" || op == "copy" {
		if checked.source, err = checked.pointer(fields, "from"); err != nil {
			return nil, err
		}
	}
	held, hasValue := fields.Get("value")
	if (op == "add" || op == "replace" || op == "test") && !hasValue {
		return nil, checked.refuse(op + " needs a value")
	}
	checked.value = held
	return checked, nil
}

// made is document with this change made: changed in place where it can be, so document
// must be Apply's own copy.
func (c *change) made(document any) (any, error) {
	switch c.op {
	case "test":
		return c.test(document)
	case "remove":
		return c.remove(document, c.path)
	case "replace":
		return c.replace(document, c.path, value.Copy(c.value))
	case "add":
		return c.add(document, c.path, value.Copy(c.value))
	}
	held, err := c.get(document, c.source)
	if err != nil {
		return nil, err
	}
	moved := value.Copy(held)
	if c.op == "move" {
		if len(c.path) > len(c.source) && slices.Equal(c.path[:len(c.source)], c.source) {
			return nil, c.refuse("it moves " + written(c.source) + " into itself")
		}
		if document, err = c.remove(document, c.source); err != nil {
			return nil, err
		}
	}
	return c.add(document, c.path, moved)
}

func (c *change) test(document any) (any, error) {
	held, err := c.get(document, c.path)
	if err != nil {
		return nil, err
	}
	if !equal(held, c.value) {
		return nil, c.refuse(written(c.path) + " does not hold the value tested")
	}
	return document, nil
}

// Reading the change -------------------------------------------------------------------

// pointer is the JSON Pointer a change holds under key, as the keys and item numbers it
// names, from the document down.
func (c *change) pointer(fields yamltext.Ordered, key string) ([]string, error) {
	held, _ := fields.Get(key)
	pointer, ok := held.(string)
	if !ok {
		return nil, c.refuse("it has no " + key + ", a JSON Pointer such as /a/0")
	}
	if pointer != "" && !strings.HasPrefix(pointer, "/") {
		return nil, c.refuse("its " + key + " " + pointer + " is not a JSON Pointer: it must start with /")
	}
	if hasLoneTilde(pointer) {
		return nil, c.refuse("its " + key + " " + pointer + " has a ~ that is not ~0 or ~1")
	}
	parts := strings.Split(pointer, "/")[1:]
	for index, part := range parts {
		parts[index] = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
	}
	return parts, nil
}

// hasLoneTilde reports whether a pointer has a ~ that neither 0 nor 1 follows.
func hasLoneTilde(pointer string) bool {
	for index := range len(pointer) {
		if pointer[index] != '~' {
			continue
		}
		if index+1 == len(pointer) || (pointer[index+1] != '0' && pointer[index+1] != '1') {
			return true
		}
	}
	return false
}

func (c *change) refuse(why string) error {
	return errs.Inputf("cannot apply change %d of the patch: %s", c.number, why).WithHint("%s", hint)
}

// Making it ----------------------------------------------------------------------------

// get is what path names in document.
func (c *change) get(document any, path []string) (any, error) {
	node := document
	for depth, part := range path {
		next, err := c.step(node, part, path[:depth+1])
		if err != nil {
			return nil, err
		}
		node = next
	}
	return node, nil
}

// step is what part names in node: a key of an object, or an item of a list. path is the
// way to it, for the refusal.
func (c *change) step(node any, part string, path []string) (any, error) {
	switch found := node.(type) {
	case yamltext.Ordered:
		if held, ok := found.Get(part); ok {
			return held, nil
		}
	case []any:
		index, err := c.index(found, part, path, false)
		if err != nil {
			return nil, err
		}
		return found[index], nil
	}
	return nil, c.refuse(written(path) + " names nothing in the document")
}

// index is the item part names in a list: - (when adding) is after the last.
func (c *change) index(items []any, part string, path []string, adding bool) (int, error) {
	if adding && part == "-" {
		return len(items), nil
	}
	last := len(items) - 1
	if adding {
		last = len(items)
	}
	number, ok := itemNumber(part)
	if !ok || number > last {
		return 0, c.refuse(written(path) + " names no item of the list there")
	}
	return number, nil
}

// itemNumber is the number a pointer writes an item's as: 0, or digits with no zero
// before them, and ASCII's digits alone. One too big for an int is the number of no item.
func itemNumber(part string) (int, bool) {
	if part == "" || (part[0] == '0' && part != "0") {
		return 0, false
	}
	for _, digit := range []byte(part) {
		if digit < '0' || digit > '9' {
			return 0, false
		}
	}
	number, err := strconv.Atoi(part)
	return number, err == nil
}

// within is node with the parent of what path names altered. alter is given the parent
// and gives what to put in its place, and every object and list on the way down to it is
// then given the one changed inside it: a slice that grows or shrinks is a new slice, so
// what holds it must be told, where Python changes a dict or a list where it is. depth is
// how far down path node is, 0 for the document.
func (c *change) within(node any, path []string, depth int, alter func(parent any) (any, error)) (any, error) {
	if depth == len(path)-1 {
		return alter(node)
	}
	child, err := c.step(node, path[depth], path[:depth+1])
	if err != nil {
		return nil, err
	}
	altered, err := c.within(child, path, depth+1, alter)
	if err != nil {
		return nil, err
	}
	return put(node, path[depth], altered), nil
}

// put is node holding child where part names: node is an object with that key or a list
// with that item, as step found it to be.
func put(node any, part string, child any) any {
	switch found := node.(type) {
	case yamltext.Ordered:
		return found.Set(part, child)
	case []any:
		index, _ := strconv.Atoi(part)
		found[index] = child
	}
	return node
}

func (c *change) add(document any, path []string, held any) (any, error) {
	if len(path) == 0 {
		return held, nil
	}
	last := path[len(path)-1]
	return c.within(document, path, 0, func(parent any) (any, error) {
		switch found := parent.(type) {
		case yamltext.Ordered:
			return found.Set(last, held), nil
		case []any:
			index, err := c.index(found, last, path, true)
			if err != nil {
				return nil, err
			}
			return slices.Insert(found, index, held), nil
		}
		return nil, c.refuse(written(path[:len(path)-1]) + " is not a map or a list")
	})
}

func (c *change) replace(document any, path []string, held any) (any, error) {
	if len(path) == 0 {
		return held, nil
	}
	last := path[len(path)-1]
	return c.within(document, path, 0, func(parent any) (any, error) {
		switch found := parent.(type) {
		case yamltext.Ordered:
			if found.Has(last) {
				return found.Set(last, held), nil
			}
		case []any:
			index, err := c.index(found, last, path, false)
			if err != nil {
				return nil, err
			}
			found[index] = held
			return found, nil
		}
		return nil, c.refuse(written(path) + " names nothing in the document")
	})
}

func (c *change) remove(document any, path []string) (any, error) {
	if len(path) == 0 {
		return nil, c.refuse("it removes the document itself")
	}
	last := path[len(path)-1]
	return c.within(document, path, 0, func(parent any) (any, error) {
		switch found := parent.(type) {
		case yamltext.Ordered:
			if found.Has(last) {
				return found.Delete(last), nil
			}
		case []any:
			index, err := c.index(found, last, path, false)
			if err != nil {
				return nil, err
			}
			return slices.Delete(found, index, index+1), nil
		}
		return nil, c.refuse(written(path) + " names nothing in the document")
	})
}

// written is a path as a JSON Pointer writes it; the document itself is "the document".
func written(path []string) string {
	if len(path) == 0 {
		return "the document"
	}
	var pointer strings.Builder
	for _, part := range path {
		pointer.WriteString("/" + strings.ReplaceAll(strings.ReplaceAll(part, "~", "~0"), "/", "~1"))
	}
	return pointer.String()
}

// equal is JSON's equality: true is not 1, 1 is 1.0, and a map's keys in any order. It is
// the rule merging has, numbers compared as Python compares them.
func equal(first, second any) bool {
	return jsonmerge.Same(first, second)
}

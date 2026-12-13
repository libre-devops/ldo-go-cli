package policy

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
)

// What Append and Modify make of a resource: a copy of it, changed as each detail or
// operation says. The copy is a tree of objects that change where they are, so that a
// change reaches every place that holds the object, as a Python dict's does.

// tree is an object that changes where it is.
type tree struct {
	keys   []string
	values []any
}

// toTree is found with every object in it a *tree, copied all the way down.
func toTree(found any) any {
	switch v := found.(type) {
	case object:
		made := &tree{}
		for _, pair := range v {
			made.keys = append(made.keys, pair.Key)
			made.values = append(made.values, toTree(pair.Value))
		}
		return made
	case []any:
		made := make([]any, len(v))
		for index, item := range v {
			made[index] = toTree(item)
		}
		return made
	}
	return found
}

// fromTree is found with every *tree in it an object again.
func fromTree(found any) any {
	switch v := found.(type) {
	case *tree:
		made := make(object, len(v.keys))
		for index, key := range v.keys {
			made[index].Key, made[index].Value = key, fromTree(v.values[index])
		}
		return made
	case []any:
		made := make([]any, len(v))
		for index, item := range v {
			made[index] = fromTree(item)
		}
		return made
	}
	return found
}

// index is where key is: in any case, the first such key; or with exactFirst, the key as
// written when it is there.
func (t *tree) index(key string, exactFirst bool) int {
	if exactFirst {
		if at := slices.Index(t.keys, key); at >= 0 {
			return at
		}
	}
	folded := fold(key)
	for at, name := range t.keys {
		if fold(name) == folded {
			return at
		}
	}
	return -1
}

// get is the value of key, in any case, and whether it is there.
func (t *tree) get(key string) (any, bool) {
	if at := t.index(key, true); at >= 0 {
		return t.values[at], true
	}
	return nil, false
}

// setExact sets key, as written.
func (t *tree) setExact(key string, found any) {
	if at := slices.Index(t.keys, key); at >= 0 {
		t.values[at] = found
		return
	}
	t.keys = append(t.keys, key)
	t.values = append(t.values, found)
}

// set sets key, keeping the spelling the resource writes it with, in whatever case.
func (t *tree) set(key string, found any) {
	if at := t.index(key, false); at >= 0 {
		t.values[at] = found
		return
	}
	t.setExact(key, found)
}

// remove removes key, in any case.
func (t *tree) remove(key string) {
	if at := t.index(key, false); at >= 0 {
		t.keys = slices.Delete(t.keys, at, at+1)
		t.values = slices.Delete(t.values, at, at+1)
	}
}

// changeTarget is where Append or Modify writes: the field as named, and its path's parts.
type changeTarget struct {
	name     string
	segments []string
	tag      bool
}

func (r *run) target(name any, modifying bool) (changeTarget, error) {
	text, ok := name.(string)
	if !ok {
		return changeTarget{}, errs.Inputf("%s: field names a field, not %s", r.definition.Where("then", "details"), kind(name))
	}
	if strings.ToLower(text) == "tags" {
		return changeTarget{name: text, segments: []string{"tags"}}, nil
	}
	if tag, isTag := TagName(text); isTag {
		return changeTarget{name: text, segments: []string{"tags", tag}, tag: true}, nil
	}
	alias, err := FindAlias(text, r.settings.Catalogue)
	if err != nil {
		return changeTarget{}, err
	}
	if modifying && !alias.Modifiable {
		return changeTarget{}, errs.Inputf("%s is not modifiable, so Modify cannot change it", alias.Name).
			WithHint("Azure refuses the definition; the aliases file marks the aliases Modify may change")
	}
	segments, err := PathSegments(alias)
	if err != nil {
		return changeTarget{}, err
	}
	return changeTarget{name: alias.Name, segments: segments}, nil
}

// Append -----------------------------------------------------------------------------------

func (r *run) appendEffect() (*Result, error) {
	details, err := r.details()
	if err != nil {
		return nil, err
	}
	entries, isList := details.([]any)
	if !isList {
		entries = []any{details}
	}
	after := toTree(r.resource.Data).(*tree)
	scope := r.conditions(nil).Scope()
	for _, entry := range entries {
		mapping, ok := entry.(object)
		if !ok {
			return nil, errs.Inputf("%s: each entry is an object", r.definition.Where("then", "details"))
		}
		name, err := EvaluateText(get(mapping, "field"), scope)
		if err != nil {
			return nil, err
		}
		found, err := EvaluateDeep(get(mapping, "value"), scope)
		if err != nil {
			return nil, err
		}
		target, err := r.target(name, false)
		if err != nil {
			return nil, err
		}
		conflict, err := appendOne(after, target, found)
		if err != nil {
			return nil, err
		}
		if conflict != "" {
			return r.finish("Deny", conflict+", and an Append that would change a value Azure denies"), nil
		}
	}
	result := r.finish("Append", "the if is true, so Azure appends to the request")
	result.ResourceAfter = fromTree(after).(object)
	return result, nil
}

// containerOf is the object holding the last part of a path, made on the way when create
// is set, or nil when the path leads through something that is not an object.
func containerOf(data *tree, segments []string, create bool) *tree {
	node := data
	for _, segment := range segments[:len(segments)-1] {
		child, there := node.get(segment)
		if !there || child == nil {
			if !create {
				return nil
			}
			child = &tree{}
			node.setExact(segment, child)
		}
		next, ok := child.(*tree)
		if !ok {
			return nil
		}
		node = next
	}
	return node
}

// appendOne appends found at target, and is what it would change instead, when it would.
func appendOne(after *tree, target changeTarget, found any) (string, error) {
	last := len(target.segments) - 1
	stars := []int{}
	for index, segment := range target.segments {
		if strings.HasSuffix(segment, "[*]") {
			stars = append(stars, index)
		}
	}
	if len(stars) > 0 && (len(stars) != 1 || stars[0] != last) {
		return "", errs.Inputf("Append is evaluated for an array ([*] last), not for %s", target.name)
	}
	if len(stars) > 0 {
		segments := append(append([]string{}, target.segments[:last]...), strings.TrimSuffix(target.segments[last], "[*]"))
		node := containerOf(after, segments, true)
		if node == nil {
			return "", errs.Inputf("%s does not lead to an array in the resource", target.name)
		}
		held, _ := node.get(segments[last])
		members, _ := held.([]any)
		members = append([]any{}, members...)
		if items, isList := found.([]any); isList {
			for _, item := range items {
				members = append(members, toTree(item))
			}
		} else {
			members = append(members, toTree(found))
		}
		node.set(segments[last], members)
		return "", nil
	}
	node := containerOf(after, target.segments, true)
	if node == nil {
		return "", errs.Inputf("%s does not lead to a property in the resource", target.name)
	}
	existing, there := node.get(target.segments[last])
	if !there || existing == nil {
		node.set(target.segments[last], toTree(found))
		return "", nil
	}
	if Same(fromTree(existing), found) {
		return "", nil
	}
	return fmt.Sprintf("%s is %s and the rule appends %s", target.name, pyRepr(fromTree(existing)), pyRepr(found)), nil
}

// Modify -----------------------------------------------------------------------------------

func (r *run) modify() (*Result, error) {
	details, err := r.details()
	if err != nil {
		return nil, err
	}
	operations, _ := get(details, "operations").([]any)
	if len(operations) == 0 {
		return nil, errs.Inputf("%s: Modify needs operations", r.definition.Where("then", "details"))
	}
	after := toTree(r.resource.Data).(*tree)
	scope := r.conditions(nil).Scope()
	for number, operation := range operations {
		mapping, ok := operation.(object)
		if !ok {
			return nil, errs.Inputf("%s: an operation is an object", r.definition.Where("then", "details", "operations", number))
		}
		applies, err := r.operationApplies(mapping, scope, number)
		if err != nil {
			return nil, err
		}
		if !applies {
			continue
		}
		if err := r.applyOperation(after, mapping, scope); err != nil {
			return nil, err
		}
	}
	result := r.finish("Modify", "the if is true, so Azure modifies the resource")
	result.ResourceAfter = fromTree(after).(object)
	return result, nil
}

func (r *run) applyOperation(after *tree, operation object, scope Scope) error {
	name, err := EvaluateText(get(operation, "field"), scope)
	if err != nil {
		return err
	}
	target, err := r.target(name, true)
	if err != nil {
		return err
	}
	verb := ""
	if held, there := operation.Get("operation"); there {
		verb = strings.ToLower(pyStr(held))
	}
	found, err := EvaluateDeep(get(operation, "value"), scope)
	if err != nil {
		return err
	}
	return modifyOne(after, target, verb, found)
}

func (r *run) operationApplies(operation object, scope Scope, number int) (bool, error) {
	condition, there := operation.Get("condition")
	if !there || condition == nil {
		return true, nil
	}
	if IsExpression(condition) {
		text := condition.(string)
		node, err := Parse(text[1 : len(text)-1])
		if err != nil {
			return false, err
		}
		refused := map[string]bool{}
		for _, called := range CallsIn(node) {
			switch name := strings.ToLower(called.Name); name {
			case "field", "resourcegroup", "subscription":
				refused[name] = true
			}
		}
		if len(refused) > 0 {
			names := make([]string, 0, len(refused))
			for name := range refused {
				names = append(names, name)
			}
			sort.Strings(names)
			return false, errs.Inputf("%s: an operation's condition cannot call %s()",
				r.definition.Where("then", "details", "operations", number), strings.Join(names, ", ")).
				WithHint("Azure refuses the definition")
		}
	}
	decided, err := EvaluateText(condition, scope)
	if err != nil {
		return false, err
	}
	flag, ok := decided.(bool)
	if !ok {
		return false, failure("an operation's condition gives %s, not true or false", kind(decided))
	}
	return flag, nil
}

// modifyOne applies one Modify operation to after.
func modifyOne(after *tree, target changeTarget, verb string, found any) error {
	switch verb {
	case "addorreplace", "add", "remove":
	default:
		return errs.Inputf("%s is not a Modify operation", pyRepr(verb)).WithHint("the operations: addOrReplace, add, remove")
	}
	if verb == "remove" && !target.tag {
		return errs.Inputf("Modify removes tags only, not %s", target.name)
	}
	nodes, err := placesOf(after, target)
	if err != nil {
		return err
	}
	key := target.segments[len(target.segments)-1]
	for _, node := range nodes {
		held, there := node.get(key)
		switch {
		case verb == "remove":
			node.remove(key)
		case verb == "addorreplace" || !there || held == nil:
			node.set(key, toTree(found))
		}
	}
	return nil
}

// placesOf is each object a Modify target names a key of: one, or one for each member of
// a [*] on the way.
func placesOf(after *tree, target changeTarget) ([]*tree, error) {
	last := target.segments[len(target.segments)-1]
	if strings.HasSuffix(last, "[*]") {
		return nil, errs.Inputf("Modify sets a property, not an array's members: %s", target.name)
	}
	nodes := []any{after}
	for _, segment := range target.segments[:len(target.segments)-1] {
		nodes = stepInto(nodes, segment)
	}
	found := []*tree{}
	for _, node := range nodes {
		if held, ok := node.(*tree); ok {
			found = append(found, held)
		}
	}
	return found, nil
}

func stepInto(nodes []any, segment string) []any {
	name, star := strings.CutSuffix(segment, "[*]")
	next := []any{}
	for _, node := range nodes {
		holder, ok := node.(*tree)
		if !ok {
			continue
		}
		child, there := holder.get(name)
		if star {
			members, _ := child.([]any)
			next = append(next, members...)
			continue
		}
		switch {
		case isTree(child):
			next = append(next, child)
		case !there || child == nil:
			created := &tree{}
			holder.set(name, created)
			next = append(next, created)
		}
	}
	return next
}

func isTree(found any) bool {
	_, ok := found.(*tree)
	return ok
}

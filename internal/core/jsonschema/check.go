package jsonschema

import (
	"math/big"
	"unicode/utf8"

	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// marker is a schema met at a place in the document: which map of the schema, and the
// path to the value it is checking.
type marker struct {
	node *yamltext.Pair
	path string
}

// checker is one document checked against a schema.
type checker struct {
	schema *Schema
	// A schema met again at the same place without reading further (a $ref, or an allOf,
	// that comes back to itself) would never end: it is passed the second time.
	active map[marker]bool
}

// problems is what found, at path, breaks of node.
func (c *checker) problems(node, found any, path value.Path) []Problem {
	if flag, isFlag := node.(bool); isFlag {
		if flag {
			return []Problem{}
		}
		return []Problem{notAllowed(path)}
	}
	schema, _ := node.(yamltext.Ordered)
	id := identity(schema)
	if id == nil {
		return []Problem{} // a schema with no keywords takes anything
	}
	met := marker{node: id, path: path.Key()}
	if c.active[met] {
		return []Problem{}
	}
	c.active[met] = true
	defer delete(c.active, met)
	return c.node(schema, found, path)
}

func (c *checker) node(node yamltext.Ordered, found any, path value.Path) []Problem {
	problems := []Problem{}
	if deprecated, _ := node.Get("deprecated"); deprecated == true {
		problems = append(problems, deprecatedProblem(node, path))
	}
	if ref, has := node.Get("$ref"); has {
		name, _ := ref.(string)
		problems = append(problems, c.problems(c.schema.Resolve(name), found, path)...)
	}
	if !c.typed(node, found, path, &problems) {
		return problems
	}
	c.values(node, found, path, &problems)
	switch held := found.(type) {
	case yamltext.Ordered:
		c.mapping(node, held, path, &problems)
	case []any:
		c.list(node, held, path, &problems)
	}
	c.forms(node, found, path, &problems)
	return problems
}

// typed reports whether found is of a type node allows, and adds a problem when not.
func (c *checker) typed(node yamltext.Ordered, found any, path value.Path, problems *[]Problem) bool {
	wanted, _ := node.Get("type")
	if wanted == nil {
		return true
	}
	names := typesOf(wanted)
	if admitsAny(names, found) {
		return true
	}
	*problems = append(*problems, wrongType(node, names, found, path))
	return false
}

// typesOf is the names a type keyword holds: one, or a list of them.
func typesOf(wanted any) []string {
	if name, one := wanted.(string); one {
		return []string{name}
	}
	listed, _ := wanted.([]any)
	names := make([]string, 0, len(listed))
	for _, item := range listed {
		name, _ := item.(string)
		names = append(names, name)
	}
	return names
}

func admitsAny(names []string, found any) bool {
	for _, name := range names {
		if admits(name, found) {
			return true
		}
	}
	return false
}

// Values ----------------------------------------------------------------------------------

func (c *checker) values(node yamltext.Ordered, found any, path value.Path, problems *[]Problem) {
	if listed, has := node.Get("enum"); has {
		allowed, _ := listed.([]any)
		if !sameAsAny(found, allowed) {
			*problems = append(*problems, notOneOf(node, allowed, found, path))
		}
	}
	if fixed, has := node.Get("const"); has && !same(found, fixed) {
		message := "should be " + shown(fixed) + ", but is " + what(found)
		*problems = append(*problems, problem(path, "schema-const", message+about(node), false, "error"))
	}
	if text, isText := found.(string); isText {
		c.text(node, text, path, problems)
	}
	if value.IsNumber(found) {
		*problems = append(*problems, inRange(node, found, path)...)
	}
}

func sameAsAny(found any, allowed []any) bool {
	for _, choice := range allowed {
		if same(found, choice) {
			return true
		}
	}
	return false
}

func (c *checker) text(node yamltext.Ordered, found string, path value.Path, problems *[]Problem) {
	length := utf8.RuneCountInString(found) // Python counts characters, not bytes
	if least, has := node.Get("minLength"); has && fewer(length, least) {
		message := "is empty"
		if length > 0 {
			message = shown(found) + " has " + count(length, "character") + ", fewer than the " +
				digits(least) + " it needs"
		}
		*problems = append(*problems, problem(path, "schema-length", message+about(node), false, "error"))
	}
	if most, has := node.Get("maxLength"); has && more(length, most) {
		message := "has " + count(length, "character") + ", more than the " + digits(most) + " it may have"
		*problems = append(*problems, problem(path, "schema-length", message+about(node), false, "error"))
	}
	if written, has := node.Get("pattern"); has {
		pattern, _ := written.(string)
		if !c.schema.Search(pattern, found) {
			message := shown(found) + " does not match " + pattern
			*problems = append(*problems, problem(path, "schema-pattern", message+about(node), false, "error"))
		}
	}
}

// fewer reports whether size is less than limit, a whole number of any size.
func fewer(size int, limit any) bool {
	number, whole := value.Big(limit)
	return whole && big.NewInt(int64(size)).Cmp(number) < 0
}

// more reports whether size is more than limit, a whole number of any size.
func more(size int, limit any) bool {
	number, whole := value.Big(limit)
	return whole && big.NewInt(int64(size)).Cmp(number) > 0
}

// Maps and lists --------------------------------------------------------------------------

func (c *checker) mapping(node, found yamltext.Ordered, path value.Path, problems *[]Problem) {
	properties := schemas(node, "properties")
	if required, has := node.Get("required"); has {
		names, _ := required.([]any)
		for _, item := range names {
			name, _ := item.(string)
			if !found.Has(name) {
				schema, _ := properties.Get(name)
				*problems = append(*problems, missing(name, schema, path))
			}
		}
	}
	for _, property := range properties {
		if held, has := found.Get(property.Key); has {
			*problems = append(*problems, c.problems(property.Value, held, path.With(property.Key))...)
		}
	}
	unknown := map[string]bool{}
	for _, pair := range found {
		others := c.otherKey(node, pair.Key, pair.Value, path)
		for _, problem := range others {
			unknown[pair.Key] = unknown[pair.Key] || problem.Rule == "schema-unknown-key"
		}
		*problems = append(*problems, others...)
	}
	if names, has := node.Get("propertyNames"); has {
		for _, pair := range found {
			if !unknown[pair.Key] {
				*problems = append(*problems, c.keyName(names, pair.Key, path)...)
			}
		}
	}
	*problems = append(*problems, c.dependencies(schemas(node, "dependencies"), found, path)...)
	*problems = append(*problems, size(node, len(found), "key", "Properties", path)...)
}

// keyName is what a key's name breaks of propertyNames: a key not among those it lists,
// when it lists them (as Microsoft's schemas do in place of additionalProperties), or else
// what the name breaks of it, placed at the key.
func (c *checker) keyName(schema any, key string, path value.Path) []Problem {
	if names, lists := c.fixedTo(schema); lists {
		if sameAsAny(key, names) {
			return []Problem{}
		}
		listed := []string{}
		for _, name := range names {
			if text, isText := name.(string); isText {
				listed = append(listed, text)
			}
		}
		return []Problem{unknownKey(key, listed, nil, path)}
	}
	found := c.problems(schema, key, path.With(key))
	for number := range found {
		found[number].Key = true
	}
	return found
}

// dependencies is what a map breaks of dependencies: for each key it has, the keys that key
// needs, or the schema the map must then meet.
func (c *checker) dependencies(dependencies, found yamltext.Ordered, path value.Path) []Problem {
	problems := []Problem{}
	for _, pair := range dependencies {
		if !found.Has(pair.Key) {
			continue
		}
		names, list := pair.Value.([]any)
		if !list {
			problems = append(problems, c.problems(pair.Value, found, path)...)
			continue
		}
		for _, item := range names {
			if other, _ := item.(string); !found.Has(other) {
				message := "needs " + other + " beside it"
				problems = append(problems, problem(path.With(pair.Key), "schema-dependencies", message, true, "error"))
			}
		}
	}
	return problems
}

// schemas is the map of schemas node holds under keyword, or none.
func schemas(node yamltext.Ordered, keyword string) yamltext.Ordered {
	held, _ := node.Get(keyword)
	found, _ := held.(yamltext.Ordered)
	return found
}

// otherKey is what a key beyond those properties names breaks: of patternProperties it
// matches, or else of additionalProperties.
func (c *checker) otherKey(node yamltext.Ordered, key string, item any, path value.Path) []Problem {
	properties := schemas(node, "properties")
	patterns := schemas(node, "patternProperties")
	problems := []Problem{}
	matched := false
	for _, pattern := range patterns {
		if c.schema.Search(pattern.Key, key) {
			matched = true
			problems = append(problems, c.problems(pattern.Value, item, path.With(key))...)
		}
	}
	additional, limited := node.Get("additionalProperties")
	if properties.Has(key) || matched || !limited {
		return problems
	}
	if additional == false {
		return []Problem{unknownKey(key, properties.Keys(), patterns.Keys(), path)}
	}
	return c.problems(additional, item, path.With(key))
}

func (c *checker) list(node yamltext.Ordered, found []any, path value.Path, problems *[]Problem) {
	*problems = append(*problems, size(node, len(found), "item", "Items", path)...)
	if unique, _ := node.Get("uniqueItems"); unique == true {
		*problems = append(*problems, repeats(found, path)...)
	}
	if items, has := node.Get("items"); has {
		for number, item := range found {
			*problems = append(*problems, c.problems(items, item, path.With(number))...)
		}
	}
}

// Forms -----------------------------------------------------------------------------------

func (c *checker) forms(node yamltext.Ordered, found any, path value.Path, problems *[]Problem) {
	if all, has := node.Get("allOf"); has {
		listed, _ := all.([]any)
		for _, schema := range listed {
			*problems = append(*problems, c.problems(schema, found, path)...)
		}
	}
	if anyOf, has := node.Get("anyOf"); has {
		listed, _ := anyOf.([]any)
		*problems = append(*problems, c.anyOf(node, listed, found, path)...)
	}
	if oneOf, has := node.Get("oneOf"); has {
		listed, _ := oneOf.([]any)
		*problems = append(*problems, c.oneOf(node, listed, found, path)...)
	}
	if not, has := node.Get("not"); has && passes(c.problems(not, found, path)) {
		*problems = append(*problems,
			problem(path, "schema-not", "matches a form it must not"+about(node), false, "error"))
	}
	if condition, has := node.Get("if"); has {
		branch := "else"
		if passes(c.problems(condition, found, path)) {
			branch = "then"
		}
		if schema, has := node.Get(branch); has {
			*problems = append(*problems, c.problems(schema, found, path)...)
		}
	}
}

func (c *checker) anyOf(node yamltext.Ordered, listed []any, found any, path value.Path) []Problem {
	forms := newForms(c, listed, found, path)
	for number := range forms.forms {
		if forms.takes(number) {
			return []Problem{}
		}
	}
	return c.failed(node, forms, found, path, "schema-any-of")
}

func (c *checker) oneOf(node yamltext.Ordered, listed []any, found any, path value.Path) []Problem {
	forms := newForms(c, listed, found, path)
	passing := []string{}
	for number := range forms.forms {
		if forms.takes(number) {
			passing = append(passing, digits(number+1))
		}
	}
	if len(passing) == 1 {
		return []Problem{}
	}
	if len(passing) == 0 {
		return c.failed(node, forms, found, path, "schema-one-of")
	}
	message := "matches forms " + choices(passing, "and") + " of those it may take, where it must " +
		"match only one"
	return []Problem{problem(path, "schema-one-of", message+about(node), false, "error")}
}

// failed is what to say of a value that takes none of the forms it may: which keys it
// needs, when that is all the forms say, else what is wrong with the form fitting it best.
func (c *checker) failed(node yamltext.Ordered, forms *forms, found any, path value.Path, rule string) []Problem {
	if needed := needs(forms.forms); len(needed) > 0 {
		message := "needs one of " + choices(needed, "or")
		return []Problem{problem(path, rule, message+about(node), true, "error")}
	}
	types := make([][]string, len(forms.forms))
	anyType := make([]bool, len(forms.forms))
	fitting := []int{}
	typed := false
	for number, form := range forms.forms {
		types[number], anyType[number] = c.typeOf(form)
		if len(types[number]) > 0 {
			typed = true
		}
		if anyType[number] || admitsAny(types[number], found) {
			fitting = append(fitting, number)
		}
	}
	if len(fitting) == 0 && !typed { // every form is false: nothing is allowed
		return []Problem{notAllowed(path)}
	}
	if len(fitting) == 0 {
		names := []string{}
		for _, each := range types {
			// Each form's types are taken against those of the forms before it, so a form
			// naming one twice has it twice, as the Python's does.
			known := len(names)
			for _, name := range each {
				if !contains(names[:known], name) {
					names = append(names, name)
				}
			}
		}
		return []Problem{wrongType(node, names, found, path)}
	}
	return c.best(forms, fitting, found, path, rule)
}

func contains(names []string, name string) bool {
	for _, each := range names {
		if each == name {
			return true
		}
	}
	return false
}

// fit is how well a form fits a value by its fixed keys: fewest fixed to other values,
// then most fixed to its own.
type fit struct {
	wrong int
	right int
}

func (f fit) less(other fit) bool {
	if f.wrong != other.wrong {
		return f.wrong < other.wrong
	}
	return f.right > other.right
}

// best is what is wrong with the form that fits a value best: the one whose fixed keys
// its keys match most, then with fewest problems. When every form fixes one key of it to
// other values, that key is what is wrong, and the values the forms allow it are named.
func (c *checker) best(forms *forms, fitting []int, found any, path value.Path, rule string) []Problem {
	fitOf := func(number int) fit {
		return fit{wrong: len(forms.fixed[number].wrong), right: forms.fixed[number].right}
	}
	closest := fitOf(fitting[0])
	for _, number := range fitting[1:] {
		if fitOf(number).less(closest) {
			closest = fitOf(number)
		}
	}
	tied := []int{}
	for _, number := range fitting {
		if fitOf(number) == closest {
			tied = append(tied, number)
		}
	}
	if key, one := oneWrongKey(forms, tied, closest); one {
		allowed := []any{}
		for _, number := range tied {
			// As with the types above: each form's values are taken against those of the
			// forms before it.
			known := len(allowed)
			for _, choice := range forms.fixed[number].wrong[0].choices {
				if !sameAsAny(choice, allowed[:known]) {
					allowed = append(allowed, choice)
				}
			}
		}
		held, _ := found.(yamltext.Ordered)
		at, _ := held.Get(key)
		return []Problem{notAChoice(allowed, at, path.With(key), rule, "")}
	}
	best := tied[0]
	for _, number := range tied[1:] {
		if errors(forms.problems(number)) < errors(forms.problems(best)) {
			best = number
		}
	}
	return forms.problems(best)
}

// oneWrongKey is the key every form in tied fixes to other values, when each fixes that
// one key and no other.
func oneWrongKey(forms *forms, tied []int, closest fit) (string, bool) {
	if closest.wrong != 1 {
		return "", false
	}
	key := forms.fixed[tied[0]].wrong[0].name
	for _, number := range tied[1:] {
		if forms.fixed[number].wrong[0].name != key {
			return "", false
		}
	}
	return key, true
}

// typeOf is the types a form allows, following a $ref to them; any is true for a form
// that allows every type.
func (c *checker) typeOf(form any) (names []string, any bool) {
	if form == false {
		return nil, false
	}
	schema, isMap := c.throughRefs(form, "type").(yamltext.Ordered)
	if !isMap {
		return nil, true
	}
	wanted, has := schema.Get("type")
	if !has {
		return nil, true
	}
	return typesOf(wanted), false
}

// wrongKey is a key a form fixes to other values than the map's own, and the values it
// allows it.
type wrongKey struct {
	name    string
	choices []any
}

// fixedKeys is the keys of a map that a form fixes (with a const or an enum, such as a
// type key) to other values, with the values it allows each; and how many it fixes to the
// map's own values.
type fixedKeys struct {
	wrong []wrongKey
	right int
}

func (c *checker) fixedKeys(form, found any) fixedKeys {
	fixed := fixedKeys{}
	schema, _ := c.throughRefs(form, "properties").(yamltext.Ordered)
	held, _ := schema.Get("properties")
	properties, isMap := held.(yamltext.Ordered)
	mapping, valueIsMap := found.(yamltext.Ordered)
	if !valueIsMap || !isMap {
		return fixed
	}
	for _, property := range properties {
		allowed, fixes := c.fixedTo(property.Value)
		own, has := mapping.Get(property.Key)
		if !fixes || !has {
			continue
		}
		if sameAsAny(own, allowed) {
			fixed.right++
		} else {
			fixed.wrong = append(fixed.wrong, wrongKey{name: property.Key, choices: allowed})
		}
	}
	return fixed
}

// fixedTo is the values a key's schema fixes it to, with a const or an enum, and whether
// it fixes it at all.
func (c *checker) fixedTo(schema any) ([]any, bool) {
	found, isMap := c.throughRefs(schema, "const", "enum").(yamltext.Ordered)
	if !isMap {
		return nil, false
	}
	if fixed, has := found.Get("const"); has {
		return []any{fixed}, true
	}
	if listed, _ := found.Get("enum"); isList(listed) {
		return listed.([]any), true
	}
	return nil, false
}

// throughRefs is form, or the schema its $ref leads to (and theirs), until one has one of
// keywords or there is no $ref to follow.
func (c *checker) throughRefs(form any, keywords ...string) any {
	seen := map[*yamltext.Pair]bool{}
	for {
		schema, isMap := form.(yamltext.Ordered)
		if !isMap || hasAny(schema, keywords) || seen[identity(schema)] {
			return form
		}
		ref, has := schema.Get("$ref")
		if !has {
			return form
		}
		seen[identity(schema)] = true
		name, _ := ref.(string)
		form = c.schema.Resolve(name)
	}
}

func hasAny(schema yamltext.Ordered, keywords []string) bool {
	for _, keyword := range keywords {
		if schema.Has(keyword) {
			return true
		}
	}
	return false
}

// forms is the forms a value may take (anyOf, oneOf), each checked only when what it says
// is needed. A form that fixes one of the value's keys to other values (with a const or
// an enum) cannot be taken, so it is checked only to say what is wrong with it, should it
// fit best: an action's inner actions are then checked once, by the form for its type, not
// once by every form that holds actions.
type forms struct {
	forms   []any
	fixed   []fixedKeys
	checker *checker
	value   any
	path    value.Path
	found   map[int][]Problem
}

func newForms(checking *checker, listed []any, found any, path value.Path) *forms {
	fixed := make([]fixedKeys, len(listed))
	for number, form := range listed {
		fixed[number] = checking.fixedKeys(form, found)
	}
	return &forms{
		forms: listed, fixed: fixed, checker: checking, value: found, path: path,
		found: map[int][]Problem{},
	}
}

// takes reports whether the value takes form number.
func (f *forms) takes(number int) bool {
	return len(f.fixed[number].wrong) == 0 && passes(f.problems(number))
}

// problems is what the value breaks of form number, checked the first time it is asked.
func (f *forms) problems(number int) []Problem {
	if _, checked := f.found[number]; !checked {
		f.found[number] = f.checker.problems(f.forms[number], f.value, f.path)
	}
	return f.found[number]
}

func passes(problems []Problem) bool {
	return errors(problems) == 0
}

func errors(problems []Problem) int {
	total := 0
	for _, found := range problems {
		if found.Severity == "error" {
			total++
		}
	}
	return total
}

// needs is each form's keys, when every form only names keys that are required; else
// none.
func needs(forms []any) []string {
	needed := []string{}
	for _, form := range forms {
		schema, isMap := form.(yamltext.Ordered)
		held, _ := schema.Get("required")
		required, _ := held.([]any)
		if !isMap || len(required) == 0 {
			return nil
		}
		names := make([]string, 0, len(required))
		for _, item := range required {
			name, _ := item.(string)
			names = append(names, name)
		}
		for _, pair := range schema {
			switch pair.Key {
			case "required", "description", "title", "$comment":
			default:
				return nil
			}
		}
		needed = append(needed, choices(names, "and"))
	}
	return needed
}

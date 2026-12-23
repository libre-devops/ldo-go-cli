// Package jsonschema is JSON Schema, checked with the standard library alone: what a
// document breaks of a schema, each problem with the path to the value at fault and a
// message a person can act on. It is the Python ldo's core.json_schema.
//
// It checks the keywords of draft 7, and those later drafts share with it: type, enum,
// const, required, properties, patternProperties, additionalProperties, items (one schema
// for every item), minItems, maxItems, uniqueItems, minLength, maxLength, pattern,
// minimum, maximum, exclusiveMinimum, exclusiveMaximum, multipleOf (a whole number),
// minProperties, maxProperties, propertyNames, dependencies (key names or a schema),
// allOf, anyOf, oneOf, not, if, then, else, $ref within the schema ($defs or
// definitions), and deprecated, a warning. A $ref sits beside its siblings, as in later
// drafts.
//
// A schema that uses what it cannot check is refused, naming the keyword and where it is,
// rather than half checked: a $ref to another file or a URL (nothing is fetched), and
// unevaluatedProperties, prefixItems, contains, dependentRequired and the like.
// Annotations (title, description, default, format ...) and keywords it does not know are
// passed over, as the specification says, and so is additionalItems beside an items that
// is not a list, where it has no effect. A refusal names the place in the schema where the
// keyword is written, even when a $ref led there.
//
// A schema that says it is draft 4 is read as draft 7 all the same. Microsoft's Copilot
// schemas say draft 4 and use const and propertyNames, which draft 4 does not have, so a
// draft 4 reader would let a misspelt key through.
//
// A pattern is a regular expression as JSON Schema writes them, ECMA 262's: \d is 0 to 9
// only, and $ is the end of the text. It is read as the Python reads it and matched with
// Go's regexp, or with regexp/syntax when it looks ahead or behind, so one that needs what
// neither can do (going back to a group) is refused: pattern.go says exactly which.
//
// A value that is none of those an enum lists names them, text listed in several cases
// (None and none) once, and the one meant when one is close.
//
// Where a value may take several forms (anyOf, oneOf), a problem names what is wrong with
// the form that fits it best, rather than every form's: the form for its type, then the
// form whose fixed keys (one with a const or an enum, such as a type key naming the kind
// of thing) its own keys match, then the form with fewest problems. Forms that only name
// keys that are required read as "needs one of".
//
//	schema, err := jsonschema.FromText(text, "custom-detection.schema.json")
//	for _, problem := range schema.Check(document) {
//		fmt.Println(problem.Path, problem.Severity, problem.Rule, problem.Message)
//	}
//
// A schema and a document are in core/value's shape. The cases it must meet, with the
// Python ldo and LibreDevOpsHelpers' Test-LdoYaml, are fakes/sharedcases' json-schema.json.
package jsonschema

import (
	"math/big"
	"strconv"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Problem is what a document breaks of a schema: the path to the value at fault (keys and
// item numbers), whether it is placed at the value's key (or at the map or list it is
// about) rather than the value, and how much it matters, by which rule, and why. It is
// jsontext's, which names it so that its Check can take a schema.
type Problem = jsontext.Problem

// What a keyword holds, for checking a schema before it is used.
const (
	holdsSchema = iota + 1
	holdsSchemaMap
	holdsSchemaList
	holdsCount
	holdsLimit
	holdsFlag
	holdsOther
)

// checked is every keyword this checks, and what each holds.
var checked = map[string]int{
	"additionalProperties": holdsSchema, "items": holdsSchema, "not": holdsSchema,
	"if": holdsSchema, "then": holdsSchema, "else": holdsSchema, "propertyNames": holdsSchema,
	"properties": holdsSchemaMap, "patternProperties": holdsSchemaMap,
	"$defs": holdsSchemaMap, "definitions": holdsSchemaMap,
	"allOf": holdsSchemaList, "anyOf": holdsSchemaList, "oneOf": holdsSchemaList,
	"minItems": holdsCount, "maxItems": holdsCount, "minLength": holdsCount,
	"maxLength": holdsCount, "minProperties": holdsCount, "maxProperties": holdsCount,
	"minimum": holdsLimit, "maximum": holdsLimit,
	"exclusiveMinimum": holdsLimit, "exclusiveMaximum": holdsLimit,
	"uniqueItems": holdsFlag, "deprecated": holdsFlag,
	"$ref": holdsOther, "type": holdsOther, "enum": holdsOther, "const": holdsOther,
	"required": holdsOther, "pattern": holdsOther, "multipleOf": holdsOther, "dependencies": holdsOther,
}

// refused is the keywords that change what is valid, which this does not check.
var refused = map[string]bool{
	"unevaluatedProperties": true, "unevaluatedItems": true, "prefixItems": true,
	"additionalItems": true, "contains": true, "minContains": true, "maxContains": true,
	"dependentRequired": true, "dependentSchemas": true, "$dynamicRef": true,
	"$dynamicAnchor": true, "$recursiveRef": true, "$recursiveAnchor": true,
}

const refusedHint = "this checks draft 7's keywords, and those later drafts share with it; check the files " +
	"with a tool that reads the whole of the schema's draft"

// typeNames is the types, in the order a message lists them.
var typeNames = []string{"string", "integer", "number", "boolean", "null", "object", "array"}

// typeWords is the types, as a message names them.
var typeWords = map[string]string{
	"string":  "text",
	"integer": "a whole number",
	"number":  "a number",
	"boolean": "true or false",
	"null":    "null",
	"object":  "a map",
	"array":   "a list",
}

// Schema is a JSON Schema, checked once for what it uses, to check documents against.
// Checking a document changes nothing in it, so one schema may check many at once.
type Schema struct {
	// Name is what messages call the schema.
	Name string
	// Root is the schema itself, in core/value's shape.
	Root any

	id       string
	patterns map[string]*pattern
	walked   map[*yamltext.Pair]bool
	targets  map[string]any
}

// New is the schema document holds, called name in messages. The error is an Input error
// saying what the schema uses that cannot be checked, and where.
func New(document any, name string) (*Schema, error) {
	schema := &Schema{
		Name:     name,
		Root:     value.Normal(document),
		patterns: map[string]*pattern{},
		walked:   map[*yamltext.Pair]bool{},
		targets:  map[string]any{},
	}
	if top, isMap := schema.Root.(yamltext.Ordered); isMap {
		if written, _ := top.Get("$id"); written != nil {
			if id, isText := written.(string); isText {
				schema.id = strings.TrimRight(id, "#")
			}
		}
	}
	if err := schema.walk(schema.Root, "#"); err != nil {
		return nil, err
	}
	return schema, nil
}

// FromText is the schema written in text as JSON, called name in messages.
func FromText(text, name string) (*Schema, error) {
	parsed, err := jsontext.Parse(text, false)
	if err != nil {
		refusal := errs.Inputf("cannot read the schema %s: %s", name, err.Error())
		if hint := errs.HintOf(err); hint != "" {
			refusal = refusal.WithHint("%s", hint)
		}
		return nil, refusal
	}
	if len(parsed.Documents) != 1 {
		return nil, errs.Inputf("cannot read the schema %s: it holds more than one document", name)
	}
	return New(parsed.Documents[0], name)
}

// Check is everything document breaks of the schema, in the order found. A schema that is
// nil has nothing to break.
func (s *Schema) Check(document any) []Problem {
	if s == nil {
		return nil
	}
	checking := &checker{schema: s, active: map[marker]bool{}}
	return checking.problems(s.Root, value.Normal(document), nil)
}

// Resolve is the schema a $ref names, already known to be in this one (nil when it is
// not).
func (s *Schema) Resolve(ref string) any {
	if found, known := s.targets[ref]; known {
		return found
	}
	found, err := s.target(ref, "")
	if err != nil {
		return nil
	}
	return found
}

// Search reports whether pattern, already read as one of the schema's, matches somewhere
// in text.
func (s *Schema) Search(pattern, text string) bool {
	read, known := s.patterns[pattern]
	return known && read.search(text)
}

// Checking the schema ---------------------------------------------------------------------

// refuse is the error for a schema that cannot be used: what, and where in it.
func (s *Schema) refuse(what, pointer, hint string) error {
	refusal := errs.Inputf("cannot use the schema %s: %s (%s)", s.Name, what, pointer)
	if hint != "" {
		refusal = refusal.WithHint("%s", hint)
	}
	return refusal
}

// identity is what tells one map of a schema from another, as Python's id does: where its
// first key is kept. A map with no keys has none, and needs none, since it says nothing.
func identity(node yamltext.Ordered) *yamltext.Pair {
	if len(node) == 0 {
		return nil
	}
	return &node[0]
}

// walk checks node, the schema at pointer, and every schema inside it, once each.
func (s *Schema) walk(node any, pointer string) error {
	if _, isFlag := node.(bool); isFlag {
		return nil
	}
	schema, isMap := node.(yamltext.Ordered)
	if !isMap {
		return s.refuse("not a schema (a map, or true or false)", pointer, "")
	}
	id := identity(schema)
	if id == nil || s.walked[id] {
		return nil
	}
	s.walked[id] = true
	for _, pair := range schema {
		keyword, held := pair.Key, pair.Value
		where := pointer + "/" + escaped(keyword)
		if keyword == "additionalItems" {
			if items, _ := schema.Get("items"); !isList(items) {
				continue // it only applies after a list of items, so here it does nothing
			}
		}
		if refused[keyword] {
			return s.refuse(keyword+", which this does not check", where, refusedHint)
		}
		if holds, known := checked[keyword]; known {
			if err := s.keyword(keyword, holds, held, where); err != nil {
				return err
			}
		}
	}
	return nil
}

func isList(found any) bool {
	_, list := found.([]any)
	return list
}

func (s *Schema) keyword(keyword string, holds int, held any, where string) error {
	switch holds {
	case holdsSchema:
		return s.schemaKeyword(keyword, held, where)
	case holdsSchemaMap:
		return s.schemaMap(keyword, held, where)
	case holdsSchemaList:
		items, list := held.([]any)
		if !list || len(items) == 0 {
			return s.refuse(keyword+" that is not a list of schemas", where, "")
		}
		for number, item := range items {
			if err := s.walk(item, where+"/"+strconv.Itoa(number)); err != nil {
				return err
			}
		}
		return nil
	}
	return s.valueKeyword(keyword, holds, held, where)
}

func (s *Schema) schemaKeyword(keyword string, held any, where string) error {
	if keyword == "items" && isList(held) {
		return s.refuse("items as a list (a tuple), which this does not check", where, refusedHint)
	}
	return s.walk(held, where)
}

func (s *Schema) schemaMap(keyword string, held any, where string) error {
	schemas, isMap := held.(yamltext.Ordered)
	if !isMap {
		return s.refuse(keyword+" that is not a map of schemas", where, "")
	}
	for _, pair := range schemas {
		if keyword == "patternProperties" {
			if err := s.pattern(pair.Key, where); err != nil {
				return err
			}
		}
		if err := s.walk(pair.Value, where+"/"+escaped(pair.Key)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Schema) valueKeyword(keyword string, holds int, held any, where string) error {
	switch holds {
	case holdsCount:
		if count, whole := value.Big(held); !whole || count.Sign() < 0 {
			return s.refuse(keyword+" that is not a whole number of 0 or more", where, "")
		}
		return nil
	case holdsLimit:
		return s.limit(keyword, held, where)
	case holdsFlag:
		if _, flag := held.(bool); !flag {
			return s.refuse(keyword+" that is not true or false", where, "")
		}
		return nil
	}
	return s.other(keyword, held, where)
}

func (s *Schema) limit(keyword string, held any, where string) error {
	if _, flag := held.(bool); flag && strings.HasPrefix(keyword, "exclusive") {
		return s.refuse(keyword+" as true or false, draft 4's form, where this reads the number "+
			"later drafts write", where, "")
	}
	if !value.IsNumber(held) {
		return s.refuse(keyword+" that is not a number", where, "")
	}
	return nil
}

func (s *Schema) other(keyword string, held any, where string) error {
	switch keyword {
	case "$ref":
		ref, isText := held.(string)
		if !isText {
			return s.refuse("a $ref that is not text", where, "")
		}
		target, err := s.target(ref, where)
		if err != nil {
			return err
		}
		s.targets[ref] = target
		return s.walk(target, s.pointer(ref))
	case "type":
		return s.typed(held, where)
	case "dependencies":
		return s.dependencies(held, where)
	case "enum":
		if !isList(held) {
			return s.refuse("an enum that is not a list", where, "")
		}
	case "required":
		if names, list := held.([]any); !list || !allText(names) {
			return s.refuse("required that is not a list of key names", where, "")
		}
	case "pattern":
		written, isText := held.(string)
		if !isText {
			return s.refuse("a pattern that is not text", where, "")
		}
		return s.pattern(written, where)
	case "multipleOf":
		if divisor, whole := value.Big(held); !whole || divisor.Sign() < 1 {
			return s.refuse("a multipleOf that is not a whole number above 0, which this does not check",
				where, refusedHint)
		}
	}
	return nil
}

func allText(items []any) bool {
	for _, item := range items {
		if _, isText := item.(string); !isText {
			return false
		}
	}
	return true
}

// dependencies checks each key's dependency: the names of the keys it needs, or a schema
// the map meets when it has the key.
func (s *Schema) dependencies(held any, where string) error {
	needed, isMap := held.(yamltext.Ordered)
	if !isMap {
		return s.refuse("dependencies that is not a map", where, "")
	}
	for _, pair := range needed {
		at := where + "/" + escaped(pair.Key)
		names, list := pair.Value.([]any)
		if !list {
			if err := s.walk(pair.Value, at); err != nil {
				return err
			}
			continue
		}
		if !allText(names) {
			return s.refuse("a dependency that is not a list of key names", at, "")
		}
	}
	return nil
}

func (s *Schema) typed(held any, where string) error {
	names, list := held.([]any)
	if !list {
		names = []any{held}
	}
	known := len(names) > 0
	for _, name := range names {
		text, isText := name.(string)
		if !isText || typeWords[text] == "" {
			known = false
		}
	}
	if !known {
		return s.refuse("a type that is not one of "+choices(typeNames, "or"), where, "")
	}
	return nil
}

// pattern reads a pattern once, however often the schema writes it.
func (s *Schema) pattern(written, where string) error {
	if _, read := s.patterns[written]; read {
		return nil
	}
	read, readable := readPattern(written)
	if !readable {
		return s.refuse("the pattern "+written+", which cannot be read as a regular expression here",
			where, "")
	}
	s.patterns[written] = read
	return nil
}

// local is ref as a reference within this schema: without the schema's own $id before
// it, when it has that.
func (s *Schema) local(ref string) string {
	if s.id != "" && (ref == s.id || strings.HasPrefix(ref, s.id+"#")) {
		if rest := ref[len(s.id):]; rest != "" {
			return rest
		}
		return "#"
	}
	return ref
}

// pointer is where a $ref in this schema points, as a pointer from its top: #/...
func (s *Schema) pointer(ref string) string {
	return unquote(s.local(ref))
}

// target is the part of the schema ref names; where is the $ref, for a refusal.
func (s *Schema) target(ref, where string) (any, error) {
	target := s.local(ref)
	if !strings.HasPrefix(target, "#") {
		return nil, s.refuse("the reference "+ref+", to another file or a URL, which is not read here",
			where, "copy what it names into this schema's $defs, and refer to it there")
	}
	if target != "#" && !strings.HasPrefix(target, "#/") {
		return nil, s.refuse("the reference "+ref+", by an anchor's name, which is not read", where, "")
	}
	node := s.Root
	if target == "#" {
		return node, nil
	}
	for _, part := range strings.Split(target[2:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(unquote(part), "~1", "/"), "~0", "~")
		next, there := step(node, part)
		if !there {
			return nil, s.refuse("the reference "+ref+", which names nothing in the schema", where, "")
		}
		node = next
	}
	return node, nil
}

// step is what part names in node: a map's key, or a list's item by its number.
func step(node any, part string) (any, bool) {
	switch found := node.(type) {
	case yamltext.Ordered:
		return found.Get(part)
	case []any:
		if !allDigits(part) {
			return nil, false
		}
		number, _ := new(big.Int).SetString(part, 10)
		if !number.IsInt64() || number.Int64() >= int64(len(found)) {
			return nil, false
		}
		return found[number.Int64()], true
	}
	return nil, false
}

// allDigits reports whether text is one or more of 0 to 9, and nothing else.
func allDigits(text string) bool {
	if text == "" {
		return false
	}
	for _, char := range text {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// escaped is a key as a JSON Pointer writes it.
func escaped(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "~", "~0"), "/", "~1")
}

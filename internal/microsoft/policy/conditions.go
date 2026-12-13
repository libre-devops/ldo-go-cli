package policy

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// Evaluating a policy rule's conditions against a resource, as Azure Policy does.
//
// A condition is allOf, anyOf or not of others, or a comparison: of a field
// ({"field": "type", "equals": "..."}), of a value ({"value": "[...]", "less": 3}), or of
// a count ({"count": {"field": "...[*]", "where": {...}}, "greater": 0}).
//
// How each operator compares, from Microsoft's reference and, where it is silent, the
// reading the Python ldo's docs/policy-evaluation-notes.md gives:
//
//   - equals, like, contains, in, containsKey and their opposites compare text in any case;
//     a boolean or number compared with text is compared as its text, so true equals
//     "true". like takes one *.
//   - match and notMatch compare case and all: # is a digit, ? a letter, . any character,
//     anything else itself. matchInsensitively ignores case.
//   - less, lessOrEquals, greater and greaterOrEquals compare two numbers, or two strings
//     in any case; anything else fails the evaluation. A missing value is not less or
//     greater than anything.
//   - exists takes true or false; a property that is missing or null does not exist.
//   - A field condition on a [*] alias is true when it is true of every member, so of an
//     empty or missing array too.
//   - allOf and anyOf stop at the first condition that decides them.

// ValueCountLimit is Azure's limit on the members of one value count; past it the
// evaluation fails.
const ValueCountLimit = 100

var countName = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// Context is what a rule is evaluated with: the resource its field conditions read, the
// aliases, the parameters' values, the time, and what is known of the request and the
// assignment. FunctionResource is what field() reads when that is another resource: in an
// existenceCondition, field conditions read the related resource and field() the resource
// the rule's if matched.
type Context struct {
	Resource         *Resource
	Catalogue        *Catalogue
	Parameters       object
	Now              time.Time
	Request          object
	Policy           object
	FunctionResource *Resource
}

// Frame is one member of a count being evaluated: the member, the count's name (a value
// count) or alias (a field count), and every star bound while it is.
type Frame struct {
	Member any
	Name   string
	Alias  string
	Prefix []string
	Stars  Stars
}

// Step is one condition evaluated, for --explain: where in the rule, what it says, the
// value it compared, and the result. Members numbers the count members it was evaluated
// for.
type Step struct {
	Path      []any
	Condition string
	Value     any
	Result    bool
	Where     string
	Members   []int
}

// ShownPath is the path as text, if.allOf[0].not, with the count members it was evaluated
// for.
func (s Step) ShownPath() string {
	text := shownPath(s.Path)
	if len(s.Members) > 0 {
		numbers := make([]string, len(s.Members))
		for index, number := range s.Members {
			numbers[index] = strconv.Itoa(number + 1)
		}
		text += " (member " + strings.Join(numbers, ", ") + ")"
	}
	return text
}

func shownPath(path []any) string {
	var text strings.Builder
	for _, part := range path {
		switch v := part.(type) {
		case int:
			fmt.Fprintf(&text, "[%d]", v)
		default:
			if text.Len() > 0 {
				text.WriteString(".")
			}
			fmt.Fprint(&text, v)
		}
	}
	return text.String()
}

// extended is path with more steps, leaving path as it was.
func extended(path []any, steps ...any) []any {
	return append(append([]any{}, path...), steps...)
}

// Comparing -------------------------------------------------------------------------------

// Same reports whether two values are equal as equals compares them.
func Same(left, right any) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	_, leftText := left.(string)
	_, rightText := right.(string)
	if leftText || rightText {
		if isContainer(left) || isContainer(right) {
			return false
		}
		return fold(asText(left)) == fold(asText(right))
	}
	leftFlag, leftBool := left.(bool)
	rightFlag, rightBool := right.(bool)
	if leftBool || rightBool {
		return leftBool && rightBool && leftFlag == rightFlag
	}
	if isNumber(left) && isNumber(right) {
		order, ok := compareNumbers(left, right)
		return ok && order == 0
	}
	return sameContainer(left, right)
}

func isContainer(found any) bool {
	switch found.(type) {
	case []any, object:
		return true
	}
	return false
}

func sameContainer(left, right any) bool {
	switch a := left.(type) {
	case []any:
		b, ok := right.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for index := range a {
			if !Same(a[index], b[index]) {
				return false
			}
		}
		return true
	case object:
		b, ok := right.(object)
		if !ok || len(a) != len(b) {
			return false
		}
		for _, pair := range a {
			other, there := lookup(b, pair.Key)
			if !there || !Same(pair.Value, other) {
				return false
			}
		}
		return true
	}
	return false
}

func like(found, pattern any) (bool, error) {
	text := asText(pattern)
	if stars := strings.Count(text, "*"); stars > 1 {
		return false, errs.Inputf("like and notLike take one * wildcard, and %s has %d", util.PythonRepr(text), stars).
			WithHint("Azure refuses the definition; use match, or anyOf with two conditions")
	}
	if found == nil || isContainer(found) {
		return false, nil
	}
	parts := strings.Split(text, "*")
	for index, part := range parts {
		parts[index] = regexp.QuoteMeta(part)
	}
	return regexp.MustCompile(`(?is)\A(?:` + strings.Join(parts, ".*") + `)\z`).MatchString(asText(found)), nil
}

// MatchPattern is a match pattern as a regular expression: # a digit, ? a letter, . any
// character, anything else itself.
func MatchPattern(pattern string) string {
	var out strings.Builder
	for _, char := range pattern {
		switch char {
		case '#':
			out.WriteString("[0-9]")
		case '?':
			out.WriteString("[A-Za-z]")
		case '.':
			out.WriteString(".")
		default:
			out.WriteString(regexp.QuoteMeta(string(char)))
		}
	}
	return out.String()
}

func matcher(flags string) func(found, pattern any) (bool, error) {
	return func(found, pattern any) (bool, error) {
		if _, isText := found.(string); !isText && !isNumber(found) {
			return false, nil
		}
		expression := regexp.MustCompile(`(?s` + flags + `)\A(?:` + MatchPattern(asText(pattern)) + `)\z`)
		return expression.MatchString(asText(found)), nil
	}
}

func containsOperator(found, target any) (bool, error) {
	switch v := found.(type) {
	case string:
		return strings.Contains(fold(v), fold(asText(target))), nil
	case []any:
		for _, member := range v {
			if Same(member, target) {
				return true, nil
			}
		}
	}
	return false, nil
}

func in(found, target any) (bool, error) {
	members, ok := target.([]any)
	if !ok {
		return false, errs.Inputf("in and notIn take an array, not %s", kind(target))
	}
	for _, member := range members {
		if Same(found, member) {
			return true, nil
		}
	}
	return false, nil
}

func containsKey(found, target any) (bool, error) {
	mapping, ok := found.(object)
	return ok && has(mapping, asText(target)), nil
}

// ordered is less, lessOrEquals, greater or greaterOrEquals: holds says whether an order of
// -1, 0 or 1 passes.
func ordered(name string, holds func(order int) bool) func(found, target any) (bool, error) {
	return func(found, target any) (bool, error) {
		if found == nil {
			return false, nil
		}
		if isNumber(found) && isNumber(target) {
			order, ok := compareNumbers(found, target)
			return ok && holds(order), nil
		}
		left, leftText := found.(string)
		right, rightText := target.(string)
		if leftText && rightText {
			return holds(strings.Compare(fold(left), fold(right))), nil
		}
		return false, failure("%s compares two numbers or two strings, not %s with %s", name, kind(found), kind(target))
	}
}

func exists(found, target any) (bool, error) {
	wanted, isFlag := target.(bool)
	if text, isText := target.(string); isText {
		switch strings.ToLower(text) {
		case "true":
			wanted, isFlag = true, true
		case "false":
			wanted, isFlag = false, true
		}
	}
	if !isFlag {
		return false, errs.Inputf("exists takes true or false, not %s", pyRepr(target))
	}
	return (found != nil) == wanted, nil
}

type check func(found, target any) (bool, error)

func negated(positive check) check {
	return func(found, target any) (bool, error) {
		result, err := positive(found, target)
		return !result, err
	}
}

// Operators is every operator, in the order the hint lists them.
var Operators = []string{
	"equals", "like", "match", "matchInsensitively", "contains", "in", "containsKey",
	"notEquals", "notLike", "notMatch", "notMatchInsensitively", "notContains", "notIn", "notContainsKey",
	"less", "lessOrEquals", "greater", "greaterOrEquals", "exists",
}

// checks is each operator's check, by its name in lower case.
var checks = func() map[string]check {
	positive := map[string]check{
		"equals":             func(found, target any) (bool, error) { return Same(found, target), nil },
		"like":               like,
		"match":              matcher(""),
		"matchInsensitively": matcher("i"),
		"contains":           containsOperator,
		"in":                 in,
		"containsKey":        containsKey,
	}
	found := map[string]check{
		"less":            ordered("less", func(order int) bool { return order < 0 }),
		"lessorequals":    ordered("lessOrEquals", func(order int) bool { return order <= 0 }),
		"greater":         ordered("greater", func(order int) bool { return order > 0 }),
		"greaterorequals": ordered("greaterOrEquals", func(order int) bool { return order >= 0 }),
		"exists":          exists,
	}
	for name, positiveCheck := range positive {
		found[strings.ToLower(name)] = positiveCheck
		found["not"+strings.ToLower(name)] = negated(positiveCheck)
	}
	return found
}()

// ruleKey is the key of node that is name in any case, as Azure reads a rule's keys.
func ruleKey(node object, name string) (string, bool) { return keyOf(node, name) }

// Evaluating ------------------------------------------------------------------------------

// Conditions evaluates conditions in one context, recording each in its trace when it has
// one.
//
// With counted (field names in lower case), only field conditions on those fields count,
// as Azure decides whether a rule applies to a resource: every other condition is taken as
// true, or as false under a not, so it never decides.
type Conditions struct {
	Context *Context
	frames  []Frame
	members []int
	trace   *[]Step
	counted map[string]bool
	locate  func(path ...any) string
	stars   Stars
	scope   *RuleScope
}

// NewConditions is conditions in context, recording each step in trace when it is not nil.
func NewConditions(context *Context, trace *[]Step, counted map[string]bool, locate func(path ...any) string) *Conditions {
	return newConditions(context, nil, nil, trace, counted, locate)
}

func newConditions(context *Context, frames []Frame, members []int, trace *[]Step, counted map[string]bool,
	locate func(path ...any) string) *Conditions {
	made := &Conditions{Context: context, frames: frames, members: members, trace: trace, counted: counted, locate: locate,
		stars: Stars{}}
	if len(frames) > 0 {
		made.stars = frames[len(frames)-1].Stars
	}
	made.scope = &RuleScope{conditions: made, context: context}
	return made
}

// Scope is what an expression in these conditions reads.
func (c *Conditions) Scope() Scope { return c.scope }

// Test reports whether the condition node (at path in the rule) is true.
func (c *Conditions) Test(node any, path []any, negate bool) (bool, error) {
	condition, ok := node.(object)
	if !ok {
		return false, errs.Inputf("%s: a condition is an object, not %s", c.where(path), kind(node))
	}
	if result, logical, err := c.logical(condition, path, negate); logical || err != nil {
		return result, err
	}
	operator, err := c.operator(condition, path)
	if err != nil {
		return false, err
	}
	if _, ok := ruleKey(condition, "field"); ok {
		return c.field(condition, operator, path, negate)
	}
	if _, ok := ruleKey(condition, "value"); ok {
		return c.value(condition, operator, path, negate)
	}
	if _, ok := ruleKey(condition, "count"); ok {
		return c.count(condition, operator, path, negate)
	}
	return false, errs.Inputf("%s: a condition needs field, value or count", c.where(path))
}

// where is where path is in the definition's file, with the path itself.
func (c *Conditions) where(path []any) string {
	shown := shownPath(path)
	place := ""
	if c.locate != nil {
		place = c.locate(path...)
	}
	if place != "" {
		return place + " (" + shown + ")"
	}
	return shown
}

// child is these conditions with one more count member being evaluated.
func (c *Conditions) child(frame Frame, number int) *Conditions {
	frames := append(append([]Frame{}, c.frames...), frame)
	members := append(append([]int{}, c.members...), number)
	return newConditions(c.Context, frames, members, c.trace, c.counted, c.locate)
}

// logical is the result of allOf, anyOf or not, and whether node is one.
func (c *Conditions) logical(node object, path []any, negate bool) (bool, bool, error) {
	for _, name := range []string{"allOf", "anyOf"} {
		key, ok := ruleKey(node, name)
		if !ok {
			continue
		}
		held, _ := node.Get(key)
		members, isList := held.([]any)
		if !isList {
			return false, true, errs.Inputf("%s: %s takes an array of conditions", c.where(extended(path, key)), name)
		}
		all := name == "allOf"
		for number, item := range members {
			result, err := c.Test(item, extended(path, key, number), negate)
			if err != nil {
				return false, true, err
			}
			if result != all {
				return !all, true, nil
			}
		}
		return all, true, nil
	}
	key, ok := ruleKey(node, "not")
	if !ok {
		return false, false, nil
	}
	held, _ := node.Get(key)
	result, err := c.Test(held, extended(path, key), !negate)
	return !result, true, err
}

// isOperator reports whether a key is an operator's name, in any case.
func isOperator(key string) bool {
	_, ok := checks[strings.ToLower(key)]
	return ok
}

func (c *Conditions) operator(node object, path []any) (string, error) {
	found := []string{}
	for _, key := range node.Keys() {
		lowered := strings.ToLower(key)
		switch {
		case isOperator(key):
			found = append(found, key)
		case lowered != "field" && lowered != "value" && lowered != "count":
			return "", errs.Inputf("%s: %s is not an operator", c.where(path), util.PythonRepr(key)).
				WithHint("the operators: %s", strings.Join(Operators, ", "))
		}
	}
	if len(found) != 1 {
		return "", errs.Inputf("%s: a condition takes one operator, not %d", c.where(path), len(found))
	}
	return found[0], nil
}

func (c *Conditions) target(node object, operator string) (any, error) {
	held, _ := node.Get(operator)
	return EvaluateText(held, c.scope)
}

func (c *Conditions) compare(operator string, found, target any, collection bool) (bool, error) {
	test := checks[strings.ToLower(operator)]
	if !collection {
		return test(found, target)
	}
	for _, member := range found.([]any) {
		result, err := test(member, target)
		if err != nil || !result {
			return false, err
		}
	}
	return true, nil
}

// written is node's value under name in any case, as a rule writes it.
func written(node object, name string) any {
	key, ok := ruleKey(node, name)
	if !ok {
		return nil
	}
	held, _ := node.Get(key)
	return held
}

func (c *Conditions) field(node object, operator string, path []any, negate bool) (bool, error) {
	name, err := EvaluateText(written(node, "field"), c.scope)
	if err != nil {
		return false, err
	}
	text, ok := name.(string)
	if !ok {
		return false, errs.Inputf("%s: field names a field, not %s", c.where(path), kind(name))
	}
	if c.counted != nil && !c.counted[strings.ToLower(text)] {
		return !negate, nil
	}
	found, err := Resolve(c.Context.Resource, text, c.Context.Catalogue, c.stars)
	if err != nil {
		return false, err
	}
	target, err := c.target(node, operator)
	if err != nil {
		return false, err
	}
	shown := found.Value()
	if found.Collection {
		shown = append([]any{}, found.Values...)
	}
	result, err := c.compare(operator, shown, target, found.Collection)
	if err != nil {
		return false, err
	}
	c.record(path, fmt.Sprintf("field %s %s %s", text, operator, shownValue(target)), shown, result)
	return result, nil
}

func (c *Conditions) value(node object, operator string, path []any, negate bool) (bool, error) {
	if c.counted != nil {
		return !negate, nil
	}
	given := written(node, "value")
	found, err := EvaluateText(given, c.scope)
	if err != nil {
		return false, err
	}
	target, err := c.target(node, operator)
	if err != nil {
		return false, err
	}
	result, err := c.compare(operator, found, target, false)
	if err != nil {
		return false, err
	}
	c.record(path, fmt.Sprintf("value %s %s %s", shownValue(given), operator, shownValue(target)), found, result)
	return result, nil
}

func (c *Conditions) count(node object, operator string, path []any, negate bool) (bool, error) {
	if c.counted != nil {
		return !negate, nil
	}
	key, _ := ruleKey(node, "count")
	held, _ := node.Get(key)
	countPath := extended(path, key)
	spec, ok := held.(object)
	if !ok {
		return false, errs.Inputf("%s: count is an object", c.where(countPath))
	}
	frames, what, err := c.countMembers(spec, countPath)
	if err != nil {
		return false, err
	}
	whereKey, hasWhere := ruleKey(spec, "where")
	total := 0
	for number, frame := range frames {
		matched := true
		if hasWhere {
			condition, _ := spec.Get(whereKey)
			matched, err = c.child(frame, number).Test(condition, extended(countPath, whereKey), false)
			if err != nil {
				return false, err
			}
		}
		if matched {
			total++
		}
	}
	target, err := c.target(node, operator)
	if err != nil {
		return false, err
	}
	result, err := c.compare(operator, whole(int64(total)), target, false)
	if err != nil {
		return false, err
	}
	c.record(path, fmt.Sprintf("count of %s %s %s", what, operator, shownValue(target)), whole(int64(total)), result)
	return result, nil
}

func (c *Conditions) countMembers(spec object, path []any) ([]Frame, string, error) {
	fieldKey, hasField := ruleKey(spec, "field")
	valueKey, hasValue := ruleKey(spec, "value")
	if hasField == hasValue {
		return nil, "", errs.Inputf("%s: count takes a field or a value", c.where(path))
	}
	if hasField {
		held, _ := spec.Get(fieldKey)
		return c.fieldMembers(held, path)
	}
	held, _ := spec.Get(valueKey)
	return c.valueMembers(spec, held, path)
}

func (c *Conditions) fieldMembers(given any, path []any) ([]Frame, string, error) {
	name, err := EvaluateText(given, c.scope)
	if err != nil {
		return nil, "", err
	}
	text, ok := name.(string)
	if !ok {
		return nil, "", errs.Inputf("%s: count.field names an alias, not %s", c.where(path), kind(name))
	}
	alias, err := FindAlias(text, c.Context.Catalogue)
	if err != nil {
		return nil, "", err
	}
	prefix, err := StarPrefix(alias)
	if err != nil {
		return nil, "", err
	}
	found, err := ReadAlias(c.Context.Resource, alias, c.stars)
	if err != nil {
		return nil, "", err
	}
	frames := []Frame{}
	for index := 0; index < len(found.Values) && index < len(found.Chains); index++ {
		frames = append(frames, Frame{Member: found.Values[index], Alias: strings.ToLower(alias.Name), Prefix: prefix,
			Stars: c.stars.merged(found.Chains[index])})
	}
	return frames, alias.Name, nil
}

func (c *Conditions) valueMembers(spec object, given any, path []any) ([]Frame, string, error) {
	var name any = "default"
	if key, ok := ruleKey(spec, "name"); ok {
		name, _ = spec.Get(key)
	}
	text, ok := name.(string)
	if !ok || !countName.MatchString(text) {
		return nil, "", errs.Inputf("%s: a count's name is letters and digits, not %s", c.where(path), pyRepr(name))
	}
	found, err := EvaluateText(given, c.scope)
	if err != nil {
		return nil, "", err
	}
	members, ok := found.([]any)
	if !ok {
		return nil, "", failure("count.value gives %s, not an array", kind(found))
	}
	if len(members) > ValueCountLimit {
		return nil, "", failure("count.value gives %d members, past Azure's limit of %d, so the evaluation fails",
			len(members), ValueCountLimit)
	}
	frames := make([]Frame, len(members))
	for index, member := range members {
		frames[index] = Frame{Member: member, Name: strings.ToLower(text), Stars: c.stars}
	}
	return frames, "value " + shownValue(given), nil
}

func (c *Conditions) record(path []any, condition string, found any, result bool) {
	if c.trace == nil {
		return
	}
	place := ""
	if c.locate != nil {
		place = c.locate(path...)
	}
	*c.trace = append(*c.trace, Step{Path: path, Condition: condition, Value: found, Result: result, Where: place,
		Members: append([]int{}, c.members...)})
}

// shownValue is text as itself, and anything else as compact JSON.
func shownValue(found any) string {
	if text, ok := found.(string); ok {
		return text
	}
	return compactJSON(found)
}

// RuleScope is what an expression in a rule reads: the parameters, the fields, the count
// members, the time, the request and the assignment.
type RuleScope struct {
	conditions *Conditions
	context    *Context
}

// Parameter is the parameter's value, or an Input error for one the definition does not
// have.
func (s *RuleScope) Parameter(name string) (any, error) {
	found, ok := lookup(s.context.Parameters, name)
	if !ok {
		return nil, errs.Inputf("the rule reads parameters(%s), which the definition does not declare", util.PythonRepr(name))
	}
	return found, nil
}

// Field is field(name) in the resource the rule matched.
func (s *RuleScope) Field(name string) (any, error) {
	resource, stars := s.context.Resource, s.conditions.stars
	if s.context.FunctionResource != nil {
		resource, stars = s.context.FunctionResource, Stars{}
	}
	found, err := Resolve(resource, name, s.context.Catalogue, stars)
	if err != nil {
		return nil, err
	}
	return found.FunctionValue(), nil
}

// Current is current(name): the member of the count it names, or a property of it.
func (s *RuleScope) Current(name string, named bool) (any, error) {
	frames := s.conditions.frames
	if len(frames) == 0 {
		return nil, errs.Inputf("current() is for the where of a count, and is outside one")
	}
	if !named {
		if len(frames) > 1 {
			return nil, errs.Inputf("current() without a name is for a count that is not nested: name the count")
		}
		return frames[len(frames)-1].Member, nil
	}
	lowered := strings.ToLower(name)
	for index := len(frames) - 1; index >= 0; index-- {
		if lowered == frames[index].Name || lowered == frames[index].Alias {
			return frames[index].Member, nil
		}
	}
	return s.currentProperty(name, frames)
}

func (s *RuleScope) currentProperty(name string, frames []Frame) (any, error) {
	alias, err := FindAlias(name, s.context.Catalogue)
	if err != nil {
		return nil, err
	}
	segments, err := PathSegments(alias)
	if err != nil {
		return nil, err
	}
	for index := len(frames) - 1; index >= 0; index-- {
		frame := frames[index]
		if len(frame.Prefix) == 0 || !under(frame.Prefix, segments) {
			continue
		}
		found, err := ReadAlias(s.context.Resource, alias, frame.Stars)
		if err != nil {
			return nil, err
		}
		if found.Collection {
			return append([]any{}, found.Values...), nil
		}
		return found.Value(), nil
	}
	return nil, errs.Inputf("current(%s) names no count it is inside", util.PythonRepr(name))
}

// Now is the time utcNow() gives.
func (s *RuleScope) Now() time.Time { return s.context.Now }

// RequestContext is what is known of the request.
func (s *RuleScope) RequestContext() object { return append(object{}, s.context.Request...) }

// Policy is the assignment and definition being evaluated.
func (s *RuleScope) Policy() object { return append(object{}, s.context.Policy...) }

// matched is the resource the rule matched.
func (s *RuleScope) matched() *Resource {
	if s.context.FunctionResource != nil {
		return s.context.FunctionResource
	}
	return s.context.Resource
}

// ResourceGroup is the resource group of the resource the rule matched.
func (s *RuleScope) ResourceGroup() (object, error) {
	resource := s.matched()
	if resource.Group() == "" {
		return nil, errs.Inputf("the rule calls resourceGroup(), and the resource has no id in a resource group").
			WithHint("give the resource its id")
	}
	id := "/subscriptions/" + resource.SubscriptionID() + "/resourceGroups/" + resource.Group()
	return object{{Key: "id", Value: id}, {Key: "name", Value: resource.Group()},
		{Key: "type", Value: "Microsoft.Resources/resourceGroups"}}, nil
}

// Subscription is the subscription of the resource the rule matched.
func (s *RuleScope) Subscription() (object, error) {
	resource := s.matched()
	if resource.SubscriptionID() == "" {
		return nil, errs.Inputf("the rule calls subscription(), and the resource has no id in a subscription").
			WithHint("give the resource its id")
	}
	return object{{Key: "id", Value: "/subscriptions/" + resource.SubscriptionID()},
		{Key: "subscriptionId", Value: resource.SubscriptionID()}}, nil
}

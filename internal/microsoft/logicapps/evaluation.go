package logicapps

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Workflow Definition Language expressions evaluated: what each one produces.
//
// The resource provider's validate endpoint says an expression parses and type-checks; it
// cannot say what the expression gives. An Evaluator works one out against values you
// supply (the trigger body, parameters, other actions' results), offline, reading it with
// ParseExpression.
//
// It is strict where the engine is: length() of null, join() of a non-array, replace() or
// toLower() of null, concat() of a number, and an index into null without ? are all
// errors, as they fail a run. Two behaviours follow the engine and are easy to forget:
// concat() takes null as an empty string, and if(), and() and or() evaluate every
// argument, so the branch not taken must be null-safe too. A function this does not model
// is an error, not a guess, and one the language does not have is named as such, with the
// one meant.
//
// Dates are UTC ISO 8601 text, written with .NET format strings (ParseTimestamp,
// FormatTimestamp). utcNow() is the time the run is given and guid() counts up from one,
// so a run gives the same output every time.

// EvaluationError is a definition that cannot be evaluated: an expression the engine
// would fail on at run time, or an action that cannot run offline. It is an Input error
// (errs.As gives it, with its hint). Action is the path of the action it happened in, once
// known.
type EvaluationError struct {
	Action string
	// located says an action was given, even an action with no name: Python's None is not
	// its empty string.
	located bool
	err     *errs.Error
}

func (e *EvaluationError) Error() string { return e.err.Message }

// Unwrap is the Input error this is, so errs.As, errs.Is and errs.HintOf answer for it.
func (e *EvaluationError) Unwrap() error { return e.err }

// Hint is the next step for the person, or empty.
func (e *EvaluationError) Hint() string { return e.err.Hint }

// evaluationError is an EvaluationError with no hint and no action.
func evaluationError(format string, args ...any) *EvaluationError {
	message := format
	if len(args) > 0 {
		message = fmt.Sprintf(format, args...)
	}
	return &EvaluationError{err: &errs.Error{Kind: errs.Input, Message: message}}
}

// hinted is the error with a hint to go with it.
func (e *EvaluationError) hinted(hint string) *EvaluationError {
	e.err.Hint = hint
	return e
}

// in is the same error as it happened in an action: its message starts with the action's
// path.
func (e *EvaluationError) in(action string) *EvaluationError {
	message := e.err.Message
	if action != "" {
		message = action + ": " + message
	}
	return &EvaluationError{Action: action, located: true, err: &errs.Error{Kind: errs.Input, Message: message, Hint: e.err.Hint}}
}

// AsText is value as interpolation writes it: null empty, booleans lower case, JSON for
// objects and arrays.
func AsText(value any) string {
	text, _ := asText(adopt(value))
	return text
}

func asText(found any) (string, error) {
	switch held := found.(type) {
	case bool:
		if held {
			return "true", nil
		}
		return "false", nil
	case nil:
		return "", nil
	case *dict, *list:
		return dumps(held)
	}
	return str(found), nil
}

// LoopItem is one loop an expression is evaluated inside, and the item it is on. Loop is
// the Foreach's name (a string), and nil for a Filter array or a Select, which item()
// reads and items() cannot name.
type LoopItem struct {
	Loop any
	Item any
}

// State is what a run has to read from: every field may be left empty.
//
// Results maps an action's name to what actions() gives for it: its status and, when it
// produced any, inputs and outputs. Scopes names the actions each container holds, for
// result(). Now is what utcNow() gives; with none, utcNow() is an error, never the clock,
// so a run can be repeated exactly.
type State struct {
	Trigger      any
	Parameters   yamltext.Ordered
	Results      yamltext.Ordered
	Variables    yamltext.Ordered
	Items        []LoopItem     // innermost last
	Iterations   map[string]int // an Until's name to the pass it is on, from 0
	Scopes       map[string][]string
	Now          *time.Time
	WorkflowName string
}

// Evaluator evaluates expressions against a run's state: the trigger body, parameter
// values, each action's result so far, initialised variables, and the loops it is inside.
//
// Values are taken and handed back as a document holds them (see Parse): an object a
// yamltext.Ordered, a list a []any, and every number a json.Number, a float spelt as
// Python writes it (3.0, 1e+16); only NaN and the infinities are float64. On the way in
// a float64, an int and a map[string]any are taken too.
type Evaluator struct {
	trigger    any
	parameters *dict
	results    *dict
	variables  *dict
	items      []loopItem
	iterations *dict
	scopes     *dict
	now        *time.Time
	workflow   string
	guids      int64
}

// loopItem is a loop's name (text, or nil for a Filter array or Select) and its item.
type loopItem struct{ loop, item any }

// NewEvaluator is an Evaluator reading the state given.
func NewEvaluator(state State) *Evaluator {
	evaluator := &Evaluator{
		trigger:    adopt(state.Trigger),
		parameters: adopt(state.Parameters).(*dict),
		results:    adopt(state.Results).(*dict),
		variables:  adopt(state.Variables).(*dict),
		iterations: &dict{},
		scopes:     &dict{},
		now:        state.Now,
		workflow:   state.WorkflowName,
	}
	for _, item := range state.Items {
		evaluator.items = append(evaluator.items, loopItem{adopt(item.Loop), adopt(item.Item)})
	}
	for _, name := range sortedKeys(state.Iterations) {
		evaluator.iterations.set(name, big.NewInt(int64(state.Iterations[name])))
	}
	for _, name := range sortedKeys(state.Scopes) {
		members := make([]any, len(state.Scopes[name]))
		for index, member := range state.Scopes[name] {
			members[index] = member
		}
		evaluator.scopes.set(name, newList(members))
	}
	return evaluator
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Evaluate is the value of one parsed expression.
func (e *Evaluator) Evaluate(node Node) (result any, err error) {
	defer rescue(&err)
	found, err := e.evaluate(node)
	if err != nil {
		return nil, err
	}
	return plain(found)
}

// Call calls function name (case does not matter) with evaluated arguments.
func (e *Evaluator) Call(name string, arguments []any) (result any, err error) {
	defer rescue(&err)
	adopted := make([]any, len(arguments))
	for index, argument := range arguments {
		adopted[index] = adopt(argument)
	}
	found, err := e.call(name, adopted)
	if err != nil {
		return nil, err
	}
	return plain(found)
}

// Value is a definition value evaluated: @expr, @{...} within text, or an object or array
// of them.
func (e *Evaluator) Value(raw any) (result any, err error) {
	defer rescue(&err)
	found, err := e.value(adopt(raw))
	if err != nil {
		return nil, err
	}
	return plain(found)
}

// Condition is an If, Until or Switch condition evaluated: an expression, or the
// designer's object form ({"and": [{"equals": [a, b]}]}). It must come out true or false.
func (e *Evaluator) Condition(raw any) (result bool, err error) {
	defer rescue(&err)
	return e.condition(adopt(raw))
}

func (e *Evaluator) evaluate(node Node) (any, error) {
	switch found := node.(type) {
	case Literal:
		return adopt(found.Value), nil
	case Call:
		arguments := make([]any, len(found.Arguments))
		for index, argument := range found.Arguments {
			evaluated, err := e.evaluate(argument)
			if err != nil {
				return nil, err
			}
			arguments[index] = evaluated
		}
		return e.call(found.Name, arguments)
	case Index:
		base, err := e.evaluate(found.Base)
		if err != nil {
			return nil, err
		}
		key, err := e.evaluate(found.Key)
		if err != nil {
			return nil, err
		}
		return index(base, key, found.Safe)
	}
	return nil, raise("TypeError", "not an expression: %T", node)
}

func (e *Evaluator) call(name string, arguments []any) (any, error) {
	if problem := FunctionProblem(name); problem != nil && problem.Severity == "error" {
		return nil, evaluationError("%s", problem.Message)
	}
	lowered := util.ASCIILower(name)
	called, ok := stateFunctions[lowered]
	if !ok {
		called, ok = functions[lowered]
	}
	if !ok {
		return nil, evaluationError("function not modelled: %s()", name).
			hinted("mock the action that calls it, so its result is given rather than run")
	}
	result, err := e.invoke(called, arguments)
	var fault *Unhandled
	if errors.As(err, &fault) && fault.caught() {
		return nil, evaluationError("%s() cannot take %s: %s", name, reprList(arguments), fault.Message)
	}
	return result, err
}

// invoke runs a function on its arguments, giving any of Python's exceptions thrown from
// deep inside it as its error.
func (e *Evaluator) invoke(called function, arguments []any) (result any, err error) {
	defer rescue(&err)
	if err := called.accepts(len(arguments)); err != nil {
		return nil, err
	}
	return called.run(e, arguments)
}

func (e *Evaluator) value(raw any) (any, error) {
	switch held := raw.(type) {
	case *dict:
		evaluated := &dict{keys: append([]any{}, held.keys...), values: make([]any, len(held.values))}
		for position, item := range held.values {
			found, err := e.value(item)
			if err != nil {
				return nil, err
			}
			evaluated.values[position] = found
		}
		return evaluated, nil
	case *list:
		evaluated := make([]any, 0, len(held.items))
		for position := 0; position < len(held.items); position++ {
			found, err := e.value(held.items[position])
			if err != nil {
				return nil, err
			}
			evaluated = append(evaluated, found)
		}
		return newList(evaluated), nil
	case string:
		return e.text(held)
	}
	return raw, nil
}

// text is a string value evaluated: the value of the one expression it is, or its text
// with each expression's value written in.
func (e *Evaluator) text(raw string) (any, error) {
	parts, err := read(raw)
	if err != nil {
		return nil, err
	}
	if len(parts) == 1 && parts[0].node != nil && !strings.HasPrefix(raw, "@{") {
		return e.evaluate(parts[0].node)
	}
	var out strings.Builder
	for _, part := range parts {
		if part.node == nil {
			out.WriteString(part.text)
			continue
		}
		found, err := e.evaluate(part.node)
		if err != nil {
			return nil, err
		}
		written, err := asText(found)
		if err != nil {
			return nil, err
		}
		out.WriteString(written)
	}
	return out.String(), nil
}

func (e *Evaluator) condition(raw any) (bool, error) {
	var result any
	var err error
	if object, ok := raw.(*dict); ok {
		result, err = e.conditionObject(object)
	} else {
		result, err = e.value(raw)
	}
	if err != nil {
		return false, err
	}
	answer, ok := result.(bool)
	if !ok {
		return false, evaluationError("a condition gave %s, not true or false", repr(result))
	}
	return answer, nil
}

func (e *Evaluator) conditionObject(raw *dict) (bool, error) {
	if len(raw.keys) != 1 {
		return false, evaluationError("a condition object has one operator, not %s", reprList(raw.keys))
	}
	operator, operands := str(raw.keys[0]), raw.values[0]
	if operator == "not" {
		result, err := e.condition(operands)
		return !result, err
	}
	members, err := iterate(operands)
	if err != nil {
		return false, err
	}
	if operator == "and" || operator == "or" {
		return e.every(members, operator == "and")
	}
	arguments := make([]any, 0, len(members))
	for position := 0; position < len(members); position++ {
		found, err := e.value(members[position])
		if err != nil {
			return false, err
		}
		arguments = append(arguments, found)
	}
	result, err := e.call(operator, arguments)
	if err != nil {
		return false, err
	}
	return truthy(result), nil
}

// every evaluates each condition, all of them whatever the first ones give, and says
// whether all (or, when not all, any) came out true.
func (e *Evaluator) every(conditions []any, all bool) (bool, error) {
	whole, some := true, false
	for position := 0; position < len(conditions); position++ {
		result, err := e.condition(conditions[position])
		if err != nil {
			return false, err
		}
		whole = whole && result
		some = some || result
	}
	if all {
		return whole, nil
	}
	return some, nil
}

// part is one part of a string value: literal text, or an expression read (node).
type part struct {
	text string
	node Node
}

// read is a definition value in parts: literal text, and each expression read; an
// EvaluationError saying where, for one that cannot be read.
func read(raw string) ([]part, error) {
	parts, err := readParts(raw)
	if err == nil {
		return parts, nil
	}
	var fault *ExpressionError
	if !errors.As(err, &fault) {
		return nil, err
	}
	for _, problem := range ExpressionProblems(raw) {
		if problem.Rule == "expression-syntax" {
			return nil, evaluationError("%s", problem.Message)
		}
	}
	return nil, evaluationError("cannot read %s: %s", raw, fault.Reason)
}

func readParts(raw string) ([]part, error) {
	segments, err := ExpressionSegments(raw)
	if err != nil {
		return nil, err
	}
	parts := make([]part, 0, len(segments))
	for _, segment := range segments {
		if !segment.Expression {
			parts = append(parts, part{text: segment.Text})
			continue
		}
		node, err := ParseExpression(segment.Text)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part{node: node})
	}
	return parts, nil
}

// index is base[key]: a property of an object or an item of an array; null, when safe,
// where there is none.
func index(base, key any, safe bool) (any, error) {
	if base == nil {
		if safe {
			return nil, nil
		}
		return nil, evaluationError("index %s into null: use ?[ to get null instead", repr(key))
	}
	object, isObject := base.(*dict)
	if isObject {
		if err := hashable(key); err != nil {
			return nil, err
		}
		if at := object.find(key); at >= 0 {
			return object.values[at], nil
		}
	}
	if array, ok := base.(*list); ok {
		if whole, ok := asIndex(key); ok && whole.Sign() >= 0 && whole.Cmp(big.NewInt(int64(len(array.items)))) < 0 {
			return array.items[whole.Int64()], nil
		}
	}
	if safe {
		return nil, nil
	}
	if isObject {
		return nil, evaluationError("no property %s: use ?[ to get null instead", repr(key))
	}
	return nil, evaluationError("cannot index %s with %s", kind(base), repr(key))
}

// kind is what a value is, for a message: an array with its length, or its type.
func kind(found any) string {
	if array, ok := found.(*list); ok {
		return fmt.Sprintf("an array of %d", len(array.items))
	}
	return typeName(found)
}

// The functions that read the run's state --------------------------------------------------

func (e *Evaluator) triggerBody() (any, error) {
	if e.trigger == nil {
		return nil, evaluationError("triggerBody(): no trigger body was given")
	}
	return e.trigger, nil
}

// held is whether a dict has the key, as Python's "in" finds it: a TypeError for a key
// that cannot be one.
func held(object *dict, key any) (int, error) {
	if err := hashable(key); err != nil {
		return -1, err
	}
	return object.find(key), nil
}

func (e *Evaluator) parameter(name any) (any, error) {
	at, err := held(e.parameters, name)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, evaluationError("parameters('%s') has no value here", str(name))
	}
	return e.parameters.values[at], nil
}

func (e *Evaluator) variable(name any) (any, error) {
	at, err := held(e.variables, name)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, evaluationError("variables('%s') before it is initialised", str(name))
	}
	return e.variables.values[at], nil
}

func (e *Evaluator) item() (any, error) {
	if len(e.items) == 0 {
		return nil, evaluationError("item() outside a Foreach, Filter array or Select: null")
	}
	return e.items[len(e.items)-1].item, nil
}

func (e *Evaluator) loopItem(name any) (any, error) {
	for position := len(e.items) - 1; position >= 0; position-- {
		if equal(e.items[position].loop, name) {
			return e.items[position].item, nil
		}
	}
	return nil, evaluationError("items('%s') outside that Foreach", str(name))
}

func (e *Evaluator) iteration(name any) (any, error) {
	at, err := held(e.iterations, name)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, evaluationError("iterationIndexes('%s') outside that Until", str(name))
	}
	return e.iterations.values[at], nil
}

func (e *Evaluator) result(name any) (any, error) {
	at, err := held(e.results, name)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, evaluationError("a reference to %s, which has not run", repr(name))
	}
	return e.results.values[at], nil
}

func (e *Evaluator) outputs(name any) (any, error) {
	result, err := e.result(name)
	if err != nil {
		return nil, err
	}
	has, err := within("outputs", result)
	if err != nil {
		return nil, err
	}
	if !has {
		status, err := subscript(result, "status")
		if err != nil {
			return nil, err
		}
		return nil, evaluationError("outputs('%s') of an action that gave none (%s)", str(name), str(status)).
			hinted("actions('X')?['outputs'] is null-safe where outputs('X') is not")
	}
	return subscript(result, "outputs")
}

func (e *Evaluator) body(name any) (any, error) {
	outputs, err := e.outputs(name)
	if err != nil {
		return nil, err
	}
	if body, ok := dictOf(outputs).get("body"); ok {
		return body, nil
	}
	return outputs, nil
}

func (e *Evaluator) scopeResults(name any) (any, error) {
	at, err := held(e.scopes, name)
	if err != nil {
		return nil, err
	}
	if at < 0 {
		return nil, evaluationError("result('%s') of an action that holds none, or not yet run", str(name))
	}
	members, _ := e.scopes.values[at].(*list)
	found := []any{}
	for _, member := range members.items {
		if at := e.results.find(member); at >= 0 {
			found = append(found, e.results.values[at])
		}
	}
	return newList(found), nil
}

func (e *Evaluator) utcNow(layout any) (any, error) {
	if e.now == nil {
		return nil, evaluationError("utcNow(): no time was given for now").hinted("give the run a time to use as now")
	}
	return formatTimestamp(*e.now, layout)
}

func (e *Evaluator) guid(layout any) (any, error) {
	e.guids++
	digits := fmt.Sprintf("%032x", e.guids)
	dashed := digits[:8] + "-" + digits[8:12] + "-" + digits[12:16] + "-" + digits[16:20] + "-" + digits[20:]
	format, ok := layout.(string)
	if !ok {
		return nil, raise("AttributeError", "'%s' object has no attribute 'lower'", typeName(layout))
	}
	switch lower(format) {
	case "n":
		return digits, nil
	case "d":
		return dashed, nil
	case "b":
		return "{" + dashed + "}", nil
	case "p":
		return "(" + dashed + ")", nil
	}
	return nil, evaluationError("guid() format is N, D, B or P, not %s", repr(layout))
}

func (e *Evaluator) workflowOf() any {
	run := &dict{}
	run.set("id", "")
	run.set("name", "offline")
	run.set("type", "Microsoft.Logic/workflows/runs")
	workflow := &dict{}
	workflow.set("id", "")
	workflow.set("name", e.workflow)
	workflow.set("type", "Microsoft.Logic/workflows")
	workflow.set("run", run)
	return workflow
}

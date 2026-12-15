package logicapps

import (
	"math/big"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
)

// The functions of the language that are modelled, each doing what the Python ldo's does
// with whatever it is given, and failing in the same words. A function called with the
// wrong number of arguments fails as the Python function behind it does, so each carries
// that function's name and parameters.

// function is one function an expression can call.
type function struct {
	// said is the Python function's name, as its errors give it.
	said string
	// parameters are its named parameters, the last optional of them able to be left out.
	parameters []string
	optional   int
	// variadic takes any number of arguments after its parameters.
	variadic bool
	// method is called on the evaluator: Python counts the evaluator among its arguments.
	method bool
	run    func(e *Evaluator, arguments []any) (any, error)
}

// accepts is nil when the function can be called with count arguments, and the TypeError
// Python raises when it cannot.
func (f function) accepts(count int) error {
	if f.parameters == nil && !f.variadic && f.said == "" {
		return nil // Python's own int() and float(), which count their arguments themselves
	}
	required := len(f.parameters) - f.optional
	if count < required {
		missing := f.parameters[count:required]
		plural := ""
		if len(missing) > 1 {
			plural = "s"
		}
		return raise("TypeError", "%s() missing %d required positional argument%s: %s", f.said, len(missing), plural, named(missing))
	}
	if f.variadic || count <= len(f.parameters) {
		return nil
	}
	takes, given := len(f.parameters), count
	if f.method {
		takes, given, required = takes+1, given+1, required+1
	}
	verb := "were"
	if given == 1 {
		verb = "was"
	}
	if f.optional > 0 {
		return raise("TypeError", "%s() takes from %d to %d positional arguments but %d %s given", f.said, required, takes, given, verb)
	}
	plural := "s"
	if takes == 1 {
		plural = ""
	}
	return raise("TypeError", "%s() takes %d positional argument%s but %d %s given", f.said, takes, plural, given, verb)
}

// named is parameter names as Python lists the missing ones: 'a', 'a' and 'b', or
// 'a', 'b', and 'c'.
func named(names []string) string {
	quoted := make([]string, len(names))
	for index, name := range names {
		quoted[index] = "'" + name + "'"
	}
	switch len(quoted) {
	case 1:
		return quoted[0]
	case 2:
		return quoted[0] + " and " + quoted[1]
	}
	return strings.Join(quoted[:len(quoted)-1], ", ") + ", and " + quoted[len(quoted)-1]
}

// or is the argument at index, or fallback when it was left out.
func or(arguments []any, index int, fallback any) any {
	if index < len(arguments) {
		return arguments[index]
	}
	return fallback
}

// Shapes of function, by how many arguments each takes.

func variadic(said string, run func(arguments []any) (any, error)) function {
	return function{said: said, variadic: true, run: func(_ *Evaluator, arguments []any) (any, error) { return run(arguments) }}
}

func unary(said, parameter string, run func(value any) (any, error)) function {
	return function{said: said, parameters: []string{parameter}, run: func(_ *Evaluator, arguments []any) (any, error) {
		return run(arguments[0])
	}}
}

func binary(said, first, second string, run func(left, right any) (any, error)) function {
	return function{said: said, parameters: []string{first, second}, run: func(_ *Evaluator, arguments []any) (any, error) {
		return run(arguments[0], arguments[1])
	}}
}

func ternary(said string, parameters []string, run func(first, second, third any) (any, error)) function {
	return function{said: said, parameters: parameters, run: func(_ *Evaluator, arguments []any) (any, error) {
		return run(arguments[0], arguments[1], arguments[2])
	}}
}

const lambda = "<lambda>"

// functions are the functions that need nothing but their arguments, by lower case name.
var functions map[string]function

// stateFunctions are the functions that read the run's state, by lower case name.
var stateFunctions map[string]function

func init() {
	functions = map[string]function{
		"concat":          variadic("_concat", concat),
		"coalesce":        variadic(lambda, coalesce),
		"string":          unary("as_text", "value", func(value any) (any, error) { return asText(value) }),
		"if":              ternary("_if", []string{"condition", "then", "otherwise"}, ifElse),
		"and":             variadic("_and", func(values []any) (any, error) { return allOrAny("and", values) }),
		"or":              variadic("_or", func(values []any) (any, error) { return allOrAny("or", values) }),
		"not":             unary(lambda, "value", not),
		"equals":          binary(lambda, "left", "right", func(left, right any) (any, error) { return equal(left, right), nil }),
		"greater":         comparison(">"),
		"greaterorequals": comparison(">="),
		"less":            comparison("<"),
		"lessorequals":    comparison("<="),
		"length":          unary("_length", "value", lengthOf),
		"empty":           unary("_empty", "value", empty),
		"join":            binary("_join", "values", "separator", join),
		"take":            binary(lambda, "value", "count", func(value, count any) (any, error) { return slice(value, nil, count) }),
		"skip":            binary(lambda, "value", "count", func(value, count any) (any, error) { return slice(value, count, nil) }),
		"first":           unary("_first", "value", first),
		"last":            unary("_last", "value", last),
		"split":           binary(lambda, "text", "separator", split),
		"tolower":         textFunction("toLower", func(text string) (any, error) { return lower(text), nil }),
		"toupper":         textFunction("toUpper", func(text string) (any, error) { return upper(text), nil }),
		"trim":            textFunction("trim", func(text string) (any, error) { return util.PythonStrip(text), nil }),
		"startswith":      binary(lambda, "text", "prefix", startsWith),
		"endswith":        binary(lambda, "text", "suffix", endsWith),
		"indexof":         binary(lambda, "text", "part", indexOf),
		"substring":       {said: "_substring", parameters: []string{"text", "start", "length"}, optional: 1, run: substring},
		"replace":         ternary("_replace", []string{"text", "old", "new"}, replace),
		"contains":        binary("_contains", "collection", "value", contains),
		"union":           variadic("_union", func(collections []any) (any, error) { return union(collections) }),
		"createarray": variadic(lambda, func(values []any) (any, error) {
			return newList(append([]any{}, values...)), nil
		}),
		"int":   {run: func(_ *Evaluator, arguments []any) (any, error) { return toInt(arguments) }},
		"float": {run: func(_ *Evaluator, arguments []any) (any, error) { return toFloat(arguments) }},
		"add":   binary(lambda, "left", "right", add),
		"sub":   binary(lambda, "left", "right", subtract),
		"mul":   binary(lambda, "left", "right", multiply),
		"json":  unary(lambda, "text", fromJSON),
		"decodeuricomponent": textFunction("decodeUriComponent", func(text string) (any, error) {
			return unquote(text), nil
		}),
		"encodeuricomponent": textFunction("encodeUriComponent", func(text string) (any, error) {
			return quoteAll(text), nil
		}),
		"lastindexof":      binary(lambda, "text", "part", lastIndexOf),
		"min":              variadic("_extreme.<locals>.extreme", func(values []any) (any, error) { return extremeOf("min", "<", values) }),
		"max":              variadic("_extreme.<locals>.extreme", func(values []any) (any, error) { return extremeOf("max", ">", values) }),
		"sort":             {said: "_sort", parameters: []string{"values", "key"}, optional: 1, run: sortBy},
		"reverse":          unary(lambda, "values", backwards),
		"intersection":     {said: "_intersection", parameters: []string{"first"}, variadic: true, run: intersection},
		"range":            binary(lambda, "start", "count", rangeOf),
		"addproperty":      ternary("_add_property", []string{"target", "name", "value"}, addProperty),
		"setproperty":      ternary(lambda, []string{"target", "name", "value"}, setProperty),
		"removeproperty":   binary("_remove_property", "target", "name", removeProperty),
		"formatdatetime":   {said: lambda, parameters: []string{"timestamp", "layout"}, optional: 1, run: formatDateTime},
		"addtotime":        {said: "_add_to_time", parameters: []string{"timestamp", "interval", "unit", "layout"}, optional: 1, run: addToTime},
		"subtractfromtime": {said: "_subtract_from_time", parameters: []string{"timestamp", "interval", "unit", "layout"}, optional: 1, run: subtractFromTime},
		"addseconds":       addUnit("Second"),
		"addminutes":       addUnit("Minute"),
		"addhours":         addUnit("Hour"),
		"adddays":          addUnit("Day"),
		"startofhour":      startOf("hour"),
		"startofday":       startOf("day"),
		"startofmonth":     startOf("month"),
		"dayofmonth":       datePart(func(moment time.Time) int { return moment.Day() }),
		"dayofweek":        datePart(func(moment time.Time) int { return int(moment.Weekday()) }), // Sunday 0
		"dayofyear":        datePart(func(moment time.Time) int { return moment.YearDay() }),
	}
	stateFunctions = map[string]function{
		"triggerbody": method("_trigger_body", nil, func(e *Evaluator, _ []any) (any, error) { return e.triggerBody() }),
		"triggeroutputs": {said: "Evaluator.__post_init__.<locals>.<lambda>", parameters: []string{}, run: func(e *Evaluator, _ []any) (any, error) {
			body, err := e.triggerBody()
			if err != nil {
				return nil, err
			}
			outputs := &dict{}
			outputs.set("body", body)
			return outputs, nil
		}},
		"parameters":       named1("_parameter", (*Evaluator).parameter),
		"variables":        named1("_variable", (*Evaluator).variable),
		"item":             method("_item", nil, func(e *Evaluator, _ []any) (any, error) { return e.item() }),
		"items":            named1("_loop_item", (*Evaluator).loopItem),
		"iterationindexes": named1("_iteration", (*Evaluator).iteration),
		"actions":          named1("_result", (*Evaluator).result),
		"outputs":          named1("_outputs", (*Evaluator).outputs),
		"body":             named1("_body", (*Evaluator).body),
		"result":           named1("_scope_results", (*Evaluator).scopeResults),
		"utcnow":           layoutMethod("_utc_now", "o", (*Evaluator).utcNow),
		"guid":             layoutMethod("_guid", "D", (*Evaluator).guid),
		"workflow":         method("_workflow", nil, func(e *Evaluator, _ []any) (any, error) { return e.workflowOf(), nil }),
	}
}

func method(said string, parameters []string, run func(e *Evaluator, arguments []any) (any, error)) function {
	if parameters == nil {
		parameters = []string{}
	}
	return function{said: "Evaluator." + said, parameters: parameters, method: true, run: run}
}

// named1 is a state function taking one argument, a name.
func named1(said string, run func(e *Evaluator, name any) (any, error)) function {
	return method(said, []string{"name"}, func(e *Evaluator, arguments []any) (any, error) { return run(e, arguments[0]) })
}

// layoutMethod is a state function taking a format it can do without.
func layoutMethod(said, fallback string, run func(e *Evaluator, layout any) (any, error)) function {
	found := method(said, []string{"layout"}, func(e *Evaluator, arguments []any) (any, error) {
		return run(e, or(arguments, 0, fallback))
	})
	found.optional = 1
	return found
}

func comparison(operator string) function {
	return binary(lambda, "left", "right", func(left, right any) (any, error) { return ordered(operator, left, right) })
}

// textFunction is a function of one string, such as toLower().
func textFunction(name string, apply func(text string) (any, error)) function {
	return unary("_text_function.<locals>.<lambda>", "value", func(value any) (any, error) {
		text, err := stringArgument(name, value)
		if err != nil {
			return nil, err
		}
		return apply(text)
	})
}

func stringArgument(name string, value any) (string, error) {
	text, ok := value.(string)
	if !ok {
		return "", evaluationError("%s() of %s: it takes a string", name, repr(value))
	}
	return text, nil
}

func booleanArgument(name string, value any) (bool, error) {
	answer, ok := value.(bool)
	if !ok {
		return false, evaluationError("%s() of %s: it takes true or false", name, repr(value))
	}
	return answer, nil
}

func objectArgument(name string, value any) (*dict, error) {
	object, ok := value.(*dict)
	if !ok {
		return nil, evaluationError("%s() of %s: it takes an object", name, repr(value))
	}
	return object, nil
}

// concat joins strings. Null concatenates as empty (live runs depend on it, since if()
// evaluates both branches); any other non-string is an error, so a missing string() is
// caught.
func concat(values []any) (any, error) {
	var out strings.Builder
	for _, value := range values {
		if value == nil {
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil, evaluationError("concat() given %s: wrap it in string()", repr(value))
		}
		out.WriteString(text)
	}
	return out.String(), nil
}

func coalesce(values []any) (any, error) {
	for _, value := range values {
		if value != nil {
			return value, nil
		}
	}
	return nil, nil
}

func ifElse(condition, then, otherwise any) (any, error) {
	chosen, err := booleanArgument("if", condition)
	if err != nil {
		return nil, err
	}
	if chosen {
		return then, nil
	}
	return otherwise, nil
}

// allOrAny is and() or or(): every value must be true or false, whatever the others are.
func allOrAny(name string, values []any) (any, error) {
	all, some := true, false
	for _, value := range values {
		answer, err := booleanArgument(name, value)
		if err != nil {
			return nil, err
		}
		all = all && answer
		some = some || answer
	}
	if name == "and" {
		return all, nil
	}
	return some, nil
}

func not(value any) (any, error) {
	answer, err := booleanArgument("not", value)
	return !answer, err
}

func lengthOf(value any) (any, error) {
	if value == nil {
		return nil, evaluationError("length() of null")
	}
	size, err := length(value)
	return big.NewInt(int64(size)), err
}

func empty(value any) (any, error) {
	if value == nil {
		return true, nil
	}
	size, err := length(value)
	return size == 0, err
}

func join(values, separator any) (any, error) {
	array, ok := values.(*list)
	if !ok {
		return nil, evaluationError("join() of %s: it takes an array", repr(values))
	}
	between, ok := separator.(string)
	if !ok {
		return nil, raise("AttributeError", "'%s' object has no attribute 'join'", typeName(separator))
	}
	texts := make([]string, 0, len(array.items))
	for position := 0; position < len(array.items); position++ {
		text, err := asText(array.items[position])
		if err != nil {
			return nil, err
		}
		texts = append(texts, text)
	}
	return strings.Join(texts, between), nil
}

func first(value any) (any, error) {
	if array, ok := value.(*list); ok {
		if len(array.items) == 0 {
			return nil, nil
		}
		return array.items[0], nil
	}
	text, err := stringArgument("first", value)
	if err != nil {
		return nil, err
	}
	return firstRunes(text, 1), nil
}

func last(value any) (any, error) {
	if array, ok := value.(*list); ok {
		if len(array.items) == 0 {
			return nil, nil
		}
		return array.items[len(array.items)-1], nil
	}
	text, err := stringArgument("last", value)
	if err != nil {
		return nil, err
	}
	return slice(text, big.NewInt(-1), nil)
}

func split(value, separator any) (any, error) {
	text, err := stringArgument("split", value)
	if err != nil {
		return nil, err
	}
	var parts []string
	switch between := separator.(type) {
	case nil:
		parts = splitSpaces(text)
	case string:
		if between == "" {
			return nil, raise("ValueError", "empty separator")
		}
		parts = strings.Split(text, between)
	default:
		return nil, raise("TypeError", "must be str or None, not %s", typeName(separator))
	}
	items := make([]any, len(parts))
	for position, part := range parts {
		items[position] = part
	}
	return newList(items), nil
}

func startsWith(value, prefix any) (any, error) {
	text, err := stringArgument("startsWith", value)
	if err != nil {
		return nil, err
	}
	start, ok := prefix.(string)
	if !ok {
		return nil, raise("TypeError", "startswith first arg must be str or a tuple of str, not %s", typeName(prefix))
	}
	return strings.HasPrefix(text, start), nil
}

func endsWith(value, suffix any) (any, error) {
	text, err := stringArgument("endsWith", value)
	if err != nil {
		return nil, err
	}
	end, ok := suffix.(string)
	if !ok {
		return nil, raise("TypeError", "endswith first arg must be str or a tuple of str, not %s", typeName(suffix))
	}
	return strings.HasSuffix(text, end), nil
}

// argumentType is the type of an argument as Python's own methods name it when they refuse
// one: None for null, where a fault elsewhere says NoneType.
func argumentType(found any) string {
	if found == nil {
		return "None"
	}
	return typeName(found)
}

func indexOf(value, part any) (any, error) {
	text, err := stringArgument("indexOf", value)
	if err != nil {
		return nil, err
	}
	sought, ok := part.(string)
	if !ok {
		return nil, raise("TypeError", "find() argument 1 must be str, not %s", argumentType(part))
	}
	return big.NewInt(int64(characterAt(text, strings.Index(text, sought)))), nil
}

func lastIndexOf(value, part any) (any, error) {
	text, err := stringArgument("lastIndexOf", value)
	if err != nil {
		return nil, err
	}
	sought, ok := part.(string)
	if !ok {
		return nil, raise("TypeError", "rfind() argument 1 must be str, not %s", argumentType(part))
	}
	return big.NewInt(int64(characterAt(text, strings.LastIndex(text, sought)))), nil
}

func substring(_ *Evaluator, arguments []any) (any, error) {
	text, err := stringArgument("substring", arguments[0])
	if err != nil {
		return nil, err
	}
	start := arguments[1]
	size := big.NewInt(int64(runeCount(text)))
	var end any = size
	if count := or(arguments, 2, nil); count != nil {
		if end, err = add(start, count); err != nil {
			return nil, err
		}
	}
	before, err := ordered("<", start, new(big.Int))
	if err != nil {
		return nil, err
	}
	if !before {
		past, err := ordered(">", end, size)
		if err != nil {
			return nil, err
		}
		before = past
	}
	if before {
		return nil, evaluationError("substring() past the end of %s", repr(text))
	}
	return slice(text, start, end)
}

func replace(value, old, replacement any) (any, error) {
	text, err := stringArgument("replace", value)
	if err != nil {
		return nil, err
	}
	sought, ok := old.(string)
	if !ok {
		return nil, raise("TypeError", "replace() argument 1 must be str, not %s", argumentType(old))
	}
	with, ok := replacement.(string)
	if !ok {
		return nil, raise("TypeError", "replace() argument 2 must be str, not %s", argumentType(replacement))
	}
	return strings.ReplaceAll(text, sought, with), nil
}

func contains(collection, value any) (any, error) {
	switch collection.(type) {
	case string, *list, *dict:
		return within(value, collection)
	}
	return nil, evaluationError("contains() on %s", repr(collection))
}

// union is each collection's items, each kept the first time it is met.
func union(collections []any) (*list, error) {
	found := []any{}
	for _, collection := range collections {
		items, err := iterate(collection)
		if err != nil {
			return nil, err
		}
		for position := 0; position < len(items); position++ {
			if has, _ := within(items[position], &list{items: found}); !has {
				found = append(found, items[position])
			}
		}
	}
	return newList(found), nil
}

func fromJSON(text any) (any, error) {
	if written, ok := text.(string); ok {
		return loads(written)
	}
	return text, nil
}

// extremeOf is min() or max(): of its arguments, or of the one array it is given.
func extremeOf(name, operator string, values []any) (any, error) {
	items := values
	if len(values) == 1 {
		if array, ok := values[0].(*list); ok {
			items = array.items
		}
	}
	if len(items) == 0 {
		return nil, evaluationError("%s() of nothing", name)
	}
	return extreme(operator, items)
}

func sortBy(_ *Evaluator, arguments []any) (any, error) {
	array, ok := arguments[0].(*list)
	if !ok {
		return nil, evaluationError("sort() of %s: it takes an array", repr(arguments[0]))
	}
	key := or(arguments, 1, nil)
	return sorted(array.items, key, key != nil)
}

func intersection(_ *Evaluator, arguments []any) (any, error) {
	candidates, err := union(arguments[:1])
	if err != nil {
		return nil, err
	}
	found := []any{}
	for _, item := range candidates.items {
		inAll := true
		for _, other := range arguments[1:] {
			if inAll, err = within(item, other); err != nil {
				return nil, err
			}
			if !inAll {
				break
			}
		}
		if inAll {
			found = append(found, item)
		}
	}
	return newList(found), nil
}

// rangeOf is the count whole numbers from start.
func rangeOf(start, count any) (any, error) {
	end, err := add(start, count)
	if err != nil {
		return nil, err
	}
	from, ok := asIndex(start)
	if !ok {
		return nil, raise("TypeError", "'%s' object cannot be interpreted as an integer", typeName(start))
	}
	to, ok := asIndex(end)
	if !ok {
		return nil, raise("TypeError", "'%s' object cannot be interpreted as an integer", typeName(end))
	}
	size := new(big.Int).Sub(to, from)
	if size.Sign() <= 0 {
		return newList(nil), nil
	}
	if !size.IsInt64() {
		return nil, raise("OverflowError", "Python int too large to convert to C ssize_t")
	}
	if size.Int64() > most {
		return nil, raise("MemoryError", "")
	}
	items := make([]any, size.Int64())
	for position := range items {
		items[position] = new(big.Int).Add(from, big.NewInt(int64(position)))
	}
	return newList(items), nil
}

func addProperty(target, name, value any) (any, error) {
	object, err := objectArgument("addProperty", target)
	if err != nil {
		return nil, err
	}
	at, err := held(object, name)
	if err != nil {
		return nil, err
	}
	if at >= 0 {
		return nil, evaluationError("addProperty(): %s is already there (setProperty replaces)", repr(name))
	}
	return object.with(name, value), nil
}

func setProperty(target, name, value any) (any, error) {
	object, err := objectArgument("setProperty", target)
	if err != nil {
		return nil, err
	}
	if err := hashable(name); err != nil {
		return nil, err
	}
	return object.with(name, value), nil
}

func removeProperty(target, name any) (any, error) {
	object, err := objectArgument("removeProperty", target)
	if err != nil {
		return nil, err
	}
	kept := &dict{}
	for position, key := range object.keys {
		if !equal(key, name) {
			kept.keys = append(kept.keys, key)
			kept.values = append(kept.values, object.values[position])
		}
	}
	return kept, nil
}

func formatDateTime(_ *Evaluator, arguments []any) (any, error) {
	moment, err := parseTimestamp(arguments[0])
	if err != nil {
		return nil, err
	}
	return formatTimestamp(moment, or(arguments, 1, "o"))
}

// shifted is a timestamp moved by interval units and written with a format.
func shifted(timestamp, interval, unit, layout any) (any, error) {
	moment, err := parseTimestamp(timestamp)
	if err != nil {
		return nil, err
	}
	moved, err := shift(moment, interval, unit)
	if err != nil {
		return nil, err
	}
	return formatTimestamp(moved, layout)
}

func addToTime(_ *Evaluator, arguments []any) (any, error) {
	return shifted(arguments[0], arguments[1], arguments[2], or(arguments, 3, "o"))
}

func subtractFromTime(_ *Evaluator, arguments []any) (any, error) {
	interval, ok := arguments[1].(*big.Int)
	if !ok {
		return nil, evaluationError("subtractFromTime() by %s: it takes a whole number", repr(arguments[1]))
	}
	return shifted(arguments[0], new(big.Int).Neg(interval), arguments[2], or(arguments, 3, "o"))
}

// addUnit is addDays(), addHours() and the rest: addToTime() with the unit fixed.
func addUnit(unit string) function {
	return function{
		said: "_add_unit.<locals>.<lambda>", parameters: []string{"timestamp", "interval", "layout"}, optional: 1,
		run: func(_ *Evaluator, arguments []any) (any, error) {
			return shifted(arguments[0], arguments[1], unit, or(arguments, 2, "o"))
		},
	}
}

// startOf is startOfDay(), startOfHour() and startOfMonth().
func startOf(unit string) function {
	return function{
		said: "_start_of.<locals>.<lambda>", parameters: []string{"timestamp", "layout"}, optional: 1,
		run: func(_ *Evaluator, arguments []any) (any, error) {
			moment, err := parseTimestamp(arguments[0])
			if err != nil {
				return nil, err
			}
			return formatTimestamp(StartOf(moment, unit), or(arguments, 1, "o"))
		},
	}
}

// datePart is a function giving one number of a timestamp's date.
func datePart(read func(moment time.Time) int) function {
	return unary(lambda, "timestamp", func(timestamp any) (any, error) {
		moment, err := parseTimestamp(timestamp)
		if err != nil {
			return nil, err
		}
		return big.NewInt(int64(read(moment))), nil
	})
}

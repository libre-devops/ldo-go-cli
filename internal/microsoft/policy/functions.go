package policy

import (
	"fmt"
	"math"
	"math/big"
	"regexp"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// The template functions a policy rule may call, and those it may not.

// notInPolicy are the template functions a policy rule may not call, from Microsoft's
// list; any whose name starts list is refused too.
var notInPolicy = map[string]bool{
	"copyindex": true, "datetimeadd": true, "datetimefromepoch": true, "datetimetoepoch": true,
	"deployment": true, "environment": true, "extensionresourceid": true, "lambda": true,
	"listaccountsas": true, "listkeys": true, "listsecrets": true, "managementgroup": true,
	"newguid": true, "pickzones": true, "providers": true, "reference": true, "resourceid": true,
	"subscriptionresourceid": true, "tenantresourceid": true, "tenant": true, "variables": true,
	// These take a lambda, which a policy rule cannot write.
	"filter": true, "groupby": true, "map": true, "mapvalues": true, "reduce": true, "sort": true,
	"toobject": true,
}

// notKnown are the functions whose workings Azure does not publish, so what Azure would
// give is not known.
var notKnown = map[string]bool{"guid": true, "uniquestring": true}

// mostItems is the most items range() makes, or characters padLeft() pads to.
const mostItems = 1 << 24

// function is a template function: how many arguments it takes (most -1 for any number)
// and what it gives.
type function struct {
	least, most int
	call        func(arguments []any) (any, error)
}

// scoped is a function that reads the scope.
type scoped struct {
	least, most int
	call        func(scope Scope, arguments []any) (any, error)
}

// call is what a call gives: if() evaluated lazily, a function a rule cannot call refused
// by name, and any other with its arguments evaluated.
func call(node *Call, scope Scope) (any, error) {
	name := strings.ToLower(node.Name)
	if name == "if" {
		return lazyIf(node, scope)
	}
	if notInPolicy[name] || strings.HasPrefix(name, "list") {
		return nil, errs.Inputf("%s() is a template function a policy rule cannot call", node.Name).
			WithHint("Microsoft's list of the functions a rule may use is in " +
				"learn.microsoft.com/azure/governance/policy/concepts/definition-structure-policy-rule")
	}
	if notKnown[name] {
		return nil, errs.Inputf("%s() cannot be evaluated offline: Azure does not publish how it works", node.Name).
			WithHint("compare with what it gives in a deployment, or test without it")
	}
	values := make([]any, len(node.Arguments))
	for index, argument := range node.Arguments {
		found, err := EvaluateNode(argument, scope)
		if err != nil {
			return nil, err
		}
		values[index] = found
	}
	if reader, ok := scopedFunctions[name]; ok {
		if err := arity(node.Name, values, reader.least, reader.most); err != nil {
			return nil, err
		}
		return reader.call(scope, values)
	}
	plain, ok := functions[name]
	if !ok {
		return nil, errs.Inputf("%s() is not a function a policy rule can call", node.Name).
			WithHint("check the spelling against the template functions reference")
	}
	if err := arity(node.Name, values, plain.least, plain.most); err != nil {
		return nil, err
	}
	return plain.call(values)
}

// arity is a Failure for a call given too few or too many arguments.
func arity(name string, values []any, least, most int) error {
	count := len(values)
	if count >= least && (most < 0 || count <= most) {
		return nil
	}
	var takes string
	switch {
	case least == most:
		takes = fmt.Sprintf("%d", least)
	case most < 0:
		takes = fmt.Sprintf("at least %d", least)
	default:
		takes = fmt.Sprintf("from %d to %d", least, most)
	}
	return failure("%s() was given %s: it takes %s argument(s), not %d", name, shapes(values), takes, count)
}

// lazyIf evaluates only the branch chosen, which is how a rule guards a function that
// would fail (Microsoft's advice for substring on a short name).
func lazyIf(node *Call, scope Scope) (any, error) {
	if len(node.Arguments) != 3 {
		return nil, failure("if() takes 3 arguments, not %d", len(node.Arguments))
	}
	condition, err := EvaluateNode(node.Arguments[0], scope)
	if err != nil {
		return nil, err
	}
	chosen, ok := condition.(bool)
	if !ok {
		return nil, failure("if() needs a boolean condition, not %s", kind(condition))
	}
	if chosen {
		return EvaluateNode(node.Arguments[1], scope)
	}
	return EvaluateNode(node.Arguments[2], scope)
}

// Arguments -------------------------------------------------------------------------------

func textArgument(name string, found any) (string, error) {
	text, ok := found.(string)
	if !ok {
		return "", failure("%s() needs a string, not %s", name, kind(found))
	}
	return text, nil
}

func wholeArgument(name string, found any) (*big.Int, error) {
	number, ok := value.Big(found)
	if !ok {
		return nil, failure("%s() needs a whole number, not %s", name, kind(found))
	}
	return number, nil
}

// clamped is a whole number as an int, held within plus or minus 2^62 (past any length).
func clamped(number *big.Int) int {
	limit := big.NewInt(1 << 62)
	switch {
	case number.Cmp(limit) > 0:
		return 1 << 62
	case number.Cmp(new(big.Int).Neg(limit)) < 0:
		return -(1 << 62)
	}
	return int(number.Int64())
}

func numberArgument(name string, found any) (any, error) {
	if !isNumber(found) {
		return nil, failure("%s() needs numbers, not %s", name, kind(found))
	}
	return found, nil
}

func booleanArgument(name string, found any) (bool, error) {
	flag, ok := found.(bool)
	if !ok {
		return false, failure("%s() needs booleans, not %s", name, kind(found))
	}
	return flag, nil
}

// Strings and arrays ----------------------------------------------------------------------

func concat(values []any) (any, error) {
	if len(values) > 0 && allLists(values) {
		joined := []any{}
		for _, found := range values {
			joined = append(joined, found.([]any)...)
		}
		return joined, nil
	}
	var text strings.Builder
	for _, found := range values {
		text.WriteString(asText(found))
	}
	return text.String(), nil
}

func allLists(values []any) bool {
	for _, found := range values {
		if _, ok := found.([]any); !ok {
			return false
		}
	}
	return true
}

func allObjects(values []any) bool {
	for _, found := range values {
		if _, ok := found.(object); !ok {
			return false
		}
	}
	return true
}

func containsFunction(values []any) (any, error) {
	switch container := values[0].(type) {
	case string:
		// Microsoft's reference: a string's contains is case-sensitive.
		return strings.Contains(container, asText(values[1])), nil
	case []any:
		return contained(container, values[1]), nil
	case object:
		name, ok := values[1].(string)
		return ok && has(container, name), nil
	}
	return nil, failure("contains() needs a string, array or object, not %s", kind(values[0]))
}

// size is how long text, a list or an object is, and whether found is one.
func size(found any) (int, bool) {
	switch v := found.(type) {
	case string:
		return runeCount(v), true
	case []any:
		return len(v), true
	case object:
		return len(v), true
	}
	return 0, false
}

func empty(values []any) (any, error) {
	if values[0] == nil {
		return true, nil
	}
	length, ok := size(values[0])
	if !ok {
		return nil, failure("empty() needs a string, array or object, not %s", kind(values[0]))
	}
	return length == 0, nil
}

func length(values []any) (any, error) {
	found, ok := size(values[0])
	if !ok {
		return nil, failure("length() needs a string, array or object, not %s", kind(values[0]))
	}
	return whole(int64(found)), nil
}

// end is the first or last character or item.
func end(name string, last bool) func([]any) (any, error) {
	return func(values []any) (any, error) {
		switch v := values[0].(type) {
		case string:
			characters := []rune(v)
			if len(characters) == 0 {
				return "", nil
			}
			if last {
				return string(characters[len(characters)-1]), nil
			}
			return string(characters[0]), nil
		case []any:
			if len(v) == 0 {
				return nil, nil
			}
			if last {
				return v[len(v)-1], nil
			}
			return v[0], nil
		}
		return nil, failure("%s() needs a string or array, not %s", name, kind(values[0]))
	}
}

// slice is skip() or take(): the characters or items after count, or up to it.
func slice(name string, skipping bool) func([]any) (any, error) {
	return func(values []any) (any, error) {
		count, err := wholeArgument(name, values[1])
		if err != nil {
			return nil, err
		}
		number := max(clamped(count), 0)
		switch v := values[0].(type) {
		case string:
			characters := []rune(v)
			number = min(number, len(characters))
			if skipping {
				return string(characters[number:]), nil
			}
			return string(characters[:number]), nil
		case []any:
			number = min(number, len(v))
			if skipping {
				return append([]any{}, v[number:]...), nil
			}
			return append([]any{}, v[:number]...), nil
		}
		return nil, failure("%s() needs a string or array, not %s", name, kind(values[0]))
	}
}

func split(values []any) (any, error) {
	source, err := textArgument("split", values[0])
	if err != nil {
		return nil, err
	}
	delimiters, ok := values[1].([]any)
	if !ok {
		delimiters = []any{values[1]}
	}
	quoted := make([]string, len(delimiters))
	for index, item := range delimiters {
		text, isText := item.(string)
		if !isText || text == "" {
			return nil, failure("split() needs a delimiter, or an array of them")
		}
		quoted[index] = regexp.QuoteMeta(text)
	}
	if len(quoted) == 0 {
		return nil, failure("split() needs a delimiter, or an array of them")
	}
	parts := regexp.MustCompile(strings.Join(quoted, "|")).Split(source, -1)
	found := make([]any, len(parts))
	for index, part := range parts {
		found[index] = part
	}
	return found, nil
}

// findText is where wanted is in text, in any case, counted in characters: the first
// place, or the last, and -1 when it is not there.
func findText(text, wanted string, last bool) int {
	haystack, needle := fold(text), fold(wanted)
	var at int
	if last {
		at = strings.LastIndex(haystack, needle)
	} else {
		at = strings.Index(haystack, needle)
	}
	if at < 0 {
		return -1
	}
	return runeCount(haystack[:at])
}

func indexOf(values []any) (any, error) {
	// Microsoft's reference: indexOf on strings is case-insensitive.
	if items, ok := values[0].([]any); ok {
		for index, item := range items {
			if equal(item, values[1]) {
				return whole(int64(index)), nil
			}
		}
		return whole(-1), nil
	}
	text, err := textArgument("indexOf", values[0])
	if err != nil {
		return nil, err
	}
	return whole(int64(findText(text, asText(values[1]), false))), nil
}

func lastIndexOf(values []any) (any, error) {
	if items, ok := values[0].([]any); ok {
		for index := len(items) - 1; index >= 0; index-- {
			if equal(items[index], values[1]) {
				return whole(int64(index)), nil
			}
		}
		return whole(-1), nil
	}
	text, err := textArgument("lastIndexOf", values[0])
	if err != nil {
		return nil, err
	}
	return whole(int64(findText(text, asText(values[1]), true))), nil
}

// affix is startsWith() or endsWith(), in any case.
func affix(name string, starts bool) func([]any) (any, error) {
	return func(values []any) (any, error) {
		text, err := textArgument(name, values[0])
		if err != nil {
			return nil, err
		}
		if starts {
			return strings.HasPrefix(fold(text), fold(asText(values[1]))), nil
		}
		return strings.HasSuffix(fold(text), fold(asText(values[1]))), nil
	}
}

func substring(values []any) (any, error) {
	source, err := textArgument("substring", values[0])
	if err != nil {
		return nil, err
	}
	begin, err := wholeArgument("substring", values[1])
	if err != nil {
		return nil, err
	}
	characters := []rune(source)
	stop := big.NewInt(int64(len(characters)))
	if len(values) > 2 && values[2] != nil {
		count, err := wholeArgument("substring", values[2])
		if err != nil {
			return nil, err
		}
		stop = new(big.Int).Add(begin, count)
	}
	if begin.Sign() < 0 || stop.Cmp(big.NewInt(int64(len(characters)))) > 0 || stop.Cmp(begin) < 0 {
		return nil, failure("substring() reaches past the end of %s (%d characters)", util.PythonRepr(source), len(characters))
	}
	return string(characters[begin.Int64():stop.Int64()]), nil
}

func replace(values []any) (any, error) {
	text, err := textArgument("replace", values[0])
	if err != nil {
		return nil, err
	}
	return strings.ReplaceAll(text, asText(values[1]), asText(values[2])), nil
}

func padLeft(values []any) (any, error) {
	pad := any(" ")
	if len(values) > 2 {
		pad = values[2]
	}
	character, err := textArgument("padLeft", pad)
	if err != nil {
		return nil, err
	}
	if runeCount(character) != 1 {
		return nil, failure("padLeft() pads with one character")
	}
	text := asText(values[0])
	total, err := wholeArgument("padLeft", values[1])
	if err != nil {
		return nil, err
	}
	width := clamped(total)
	if width > mostItems {
		return nil, failure("padLeft() pads to at most %d characters here, not %d", mostItems, width)
	}
	if missing := width - runeCount(text); missing > 0 {
		return strings.Repeat(character, missing) + text, nil
	}
	return text, nil
}

var placeholder = regexp.MustCompile(`\{([0-9]+)(:[^}]*)?\}`)

func format(values []any) (any, error) {
	template, err := textArgument("format", values[0])
	if err != nil {
		return nil, err
	}
	given := values[1:]
	var text strings.Builder
	last := 0
	for _, found := range placeholder.FindAllStringSubmatchIndex(template, -1) {
		text.WriteString(template[last:found[0]])
		last = found[1]
		number, _ := new(big.Int).SetString(template[found[2]:found[3]], 10)
		if found[4] >= 0 {
			return nil, errs.Inputf("format() with %s cannot be evaluated offline", template[found[0]:found[1]]).
				WithHint("plain {0}, {1} ... placeholders are read offline")
		}
		if number.Cmp(big.NewInt(int64(len(given)))) >= 0 {
			return nil, failure("format() has no value for {%s}", number)
		}
		text.WriteString(asText(given[number.Int64()]))
	}
	text.WriteString(template[last:])
	return text.String(), nil
}

func join(values []any) (any, error) {
	items, ok := values[0].([]any)
	if !ok {
		return nil, failure("join() needs an array, not %s", kind(values[0]))
	}
	separator, err := textArgument("join", values[1])
	if err != nil {
		return nil, err
	}
	texts := make([]string, len(items))
	for index, item := range items {
		texts[index] = asText(item)
	}
	return strings.Join(texts, separator), nil
}

func union(values []any) (any, error) {
	if len(values) > 0 && allObjects(values) {
		merged := object{}
		for _, found := range values {
			for _, pair := range found.(object) {
				merged = merged.Set(pair.Key, pair.Value)
			}
		}
		return merged, nil
	}
	if len(values) > 0 && allLists(values) {
		joined := []any{}
		for _, found := range values {
			for _, item := range found.([]any) {
				if !contained(joined, item) {
					joined = append(joined, item)
				}
			}
		}
		return joined, nil
	}
	return nil, failure("union() needs arrays, or objects, all of one kind")
}

func intersection(values []any) (any, error) {
	others := values[1:]
	if first, ok := values[0].(object); ok && allObjects(others) {
		kept := object{}
		for _, pair := range first {
			if inEveryObject(others, pair) {
				kept = kept.Set(pair.Key, pair.Value)
			}
		}
		return kept, nil
	}
	if first, ok := values[0].([]any); ok && allLists(others) {
		kept := []any{}
		for _, item := range first {
			if inEveryList(others, item) && !contained(kept, item) {
				kept = append(kept, item)
			}
		}
		return kept, nil
	}
	return nil, failure("intersection() needs arrays, or objects, all of one kind")
}

func inEveryObject(others []any, pair yamltext.Pair) bool {
	for _, other := range others {
		found, ok := lookup(other.(object), pair.Key)
		if !ok || !equal(found, pair.Value) {
			return false
		}
	}
	return true
}

func inEveryList(others []any, item any) bool {
	for _, other := range others {
		if !contained(other.([]any), item) {
			return false
		}
	}
	return true
}

func flatten(values []any) (any, error) {
	items, ok := values[0].([]any)
	if !ok {
		return nil, failure("flatten() needs an array, not %s", kind(values[0]))
	}
	flat := []any{}
	for _, item := range items {
		if inner, isList := item.([]any); isList {
			flat = append(flat, inner...)
		} else {
			flat = append(flat, item)
		}
	}
	return flat, nil
}

func rangeFunction(values []any) (any, error) {
	begin, err := wholeArgument("range", values[0])
	if err != nil {
		return nil, err
	}
	count, err := wholeArgument("range", values[1])
	if err != nil {
		return nil, err
	}
	number := max(clamped(count), 0)
	if number > mostItems {
		return nil, failure("range() makes at most %d items here, not %d", mostItems, number)
	}
	items := make([]any, number)
	for index := range items {
		items[index] = value.FromBig(new(big.Int).Add(begin, big.NewInt(int64(index))))
	}
	return items, nil
}

func createObject(values []any) (any, error) {
	if len(values)%2 != 0 {
		return nil, failure("createObject() takes names and values in pairs")
	}
	made := object{}
	for index := 0; index < len(values); index += 2 {
		name, err := textArgument("createObject", values[index])
		if err != nil {
			return nil, err
		}
		made = made.Set(name, values[index+1])
	}
	return made, nil
}

func array(values []any) (any, error) {
	if items, ok := values[0].([]any); ok {
		return items, nil
	}
	return []any{values[0]}, nil
}

func tryGet(values []any) (any, error) {
	found := values[0]
	for _, key := range values[1:] {
		next, ok := tryStep(found, key)
		if !ok {
			return nil, nil
		}
		found = next
	}
	return found, nil
}

// tryStep is found[key], and whether it is there: a property in any case, or an item by
// its number (true and false are 1 and 0, as Python's are).
func tryStep(found, key any) (any, bool) {
	if mapping, ok := found.(object); ok {
		if name, isText := key.(string); isText {
			return lookup(mapping, name)
		}
		return nil, false
	}
	items, ok := found.([]any)
	if !ok {
		return nil, false
	}
	var index *big.Int
	switch v := key.(type) {
	case bool:
		index = big.NewInt(0)
		if v {
			index = big.NewInt(1)
		}
	default:
		number, isWhole := value.Big(key)
		if !isWhole {
			return nil, false
		}
		index = number
	}
	if index.Sign() < 0 || index.Cmp(big.NewInt(int64(len(items)))) >= 0 {
		return nil, false
	}
	return items[index.Int64()], true
}

func objectKeys(values []any) (any, error) {
	mapping, ok := values[0].(object)
	if !ok {
		return nil, failure("objectKeys() needs an object, not %s", kind(values[0]))
	}
	keys := make([]any, len(mapping))
	for index, pair := range mapping {
		keys[index] = pair.Key
	}
	return keys, nil
}

func jsonFunction(values []any) (any, error) {
	text, err := textArgument("json", values[0])
	if err != nil {
		return nil, err
	}
	found, err := jsontext.Loads(text)
	if err != nil {
		return nil, failure("json() was given text that is not JSON: %s", util.PythonRepr(text))
	}
	return found, nil
}

// Numbers, logic and comparison -----------------------------------------------------------

// arithmetic is add(), sub() or mul(): exact for two whole numbers, else in floats.
func arithmetic(name string, wholes func(a, b *big.Int) *big.Int, floats func(a, b float64) float64) func([]any) (any, error) {
	return func(values []any) (any, error) {
		first, err := numberArgument(name, values[0])
		if err != nil {
			return nil, err
		}
		second, err := numberArgument(name, values[1])
		if err != nil {
			return nil, err
		}
		a, aWhole := value.Big(first)
		b, bWhole := value.Big(second)
		if aWhole && bWhole {
			return value.FromBig(wholes(a, b)), nil
		}
		x, _ := value.Float(first)
		y, _ := value.Float(second)
		return floats(x, y), nil
	}
}

func isZero(found any) bool {
	order, ok := compareNumbers(found, whole(0))
	return ok && order == 0
}

func div(values []any) (any, error) {
	divisor, err := numberArgument("div", values[1])
	if err != nil {
		return nil, err
	}
	if isZero(divisor) {
		return nil, failure("div() cannot divide by zero")
	}
	dividend, err := numberArgument("div", values[0])
	if err != nil {
		return nil, err
	}
	a, aWhole := value.Big(dividend)
	b, bWhole := value.Big(divisor)
	if aWhole && bWhole {
		return value.FromBig(new(big.Int).Quo(a, b)), nil
	}
	x, _ := value.Float(dividend)
	y, _ := value.Float(divisor)
	return x / y, nil
}

func mod(values []any) (any, error) {
	divisor, err := wholeArgument("mod", values[1])
	if err != nil {
		return nil, err
	}
	if divisor.Sign() == 0 {
		return nil, failure("mod() cannot divide by zero")
	}
	dividend, err := wholeArgument("mod", values[0])
	if err != nil {
		return nil, err
	}
	return value.FromBig(new(big.Int).Rem(dividend, divisor)), nil
}

// extreme is max() or min(): of the numbers given, or of the array given alone. The first
// of equal ones is kept, as Python keeps it.
func extreme(name string, greatest bool) func([]any) (any, error) {
	return func(values []any) (any, error) {
		items := values
		if len(values) == 1 {
			if list, ok := values[0].([]any); ok {
				items = list
			}
		}
		if len(items) == 0 {
			return nil, failure("%s() needs at least one number", name)
		}
		for _, item := range items {
			if _, err := numberArgument(name, item); err != nil {
				return nil, err
			}
		}
		best := items[0]
		for _, item := range items[1:] {
			order, ok := compareNumbers(item, best)
			if ok && (greatest && order > 0 || !greatest && order < 0) {
				best = item
			}
		}
		return best, nil
	}
}

func intFunction(values []any) (any, error) {
	found := values[0]
	if _, ok := found.(bool); ok {
		return nil, failure("int() cannot read a boolean")
	}
	if isWhole(found) {
		return found, nil
	}
	if float, ok := found.(float64); ok {
		if math.IsInf(float, 0) || math.IsNaN(float) {
			return nil, failure("int() cannot read %s as a whole number", pythonFloat(float))
		}
		truncated, _ := big.NewFloat(math.Trunc(float)).Int(nil)
		return value.FromBig(truncated), nil
	}
	text, err := textArgument("int", found)
	if err != nil {
		return nil, err
	}
	number, ok := pythonInt(util.PythonStrip(text))
	if !ok {
		return nil, failure("int() cannot read %s as a whole number", util.PythonRepr(text))
	}
	return value.FromBig(number), nil
}

var wholeText = regexp.MustCompile(`^[+-]?[0-9](_?[0-9])*$`)

// pythonInt is text as Python's int() reads it: a sign, and digits with single
// underscores between them.
func pythonInt(text string) (*big.Int, bool) {
	if !wholeText.MatchString(text) {
		return nil, false
	}
	return new(big.Int).SetString(strings.TrimPrefix(strings.ReplaceAll(text, "_", ""), "+"), 10)
}

func floatFunction(values []any) (any, error) {
	found := values[0]
	if _, ok := found.(bool); ok {
		return nil, failure("float() cannot read a boolean")
	}
	if isNumber(found) {
		float, _ := value.Float(found)
		return float, nil
	}
	text, err := textArgument("float", found)
	if err != nil {
		return nil, err
	}
	number, ok := pythonFloatText(util.PythonStrip(text))
	if !ok {
		return nil, failure("float() cannot read %s as a number", util.PythonRepr(text))
	}
	return number, nil
}

var (
	floatText = regexp.MustCompile(`^[+-]?([0-9](_?[0-9])*(\.([0-9](_?[0-9])*)?)?|\.[0-9](_?[0-9])*)([eE][+-]?[0-9](_?[0-9])*)?$`)
	floatWord = regexp.MustCompile(`(?i)^[+-]?(inf|infinity|nan)$`)
)

// pythonFloatText is text as Python's float() reads it: a decimal number with an optional
// exponent and single underscores between digits, or inf, infinity and nan in any case.
func pythonFloatText(text string) (float64, bool) {
	if !floatText.MatchString(text) && !floatWord.MatchString(text) {
		return 0, false
	}
	return jsontext.ParseFloat(strings.ReplaceAll(text, "_", ""))
}

func boolFunction(values []any) (any, error) {
	found := values[0]
	if flag, ok := found.(bool); ok {
		return flag, nil
	}
	if number, ok := value.Big(found); ok {
		return number.Sign() != 0, nil
	}
	switch strings.ToLower(util.PythonStrip(asText(found))) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return nil, failure("bool() cannot read %s as true or false", pyRepr(found))
}

// logic is and() or or(), every argument checked before deciding.
func logic(name string, all bool) func([]any) (any, error) {
	return func(values []any) (any, error) {
		decided := all
		for _, found := range values {
			flag, err := booleanArgument(name, found)
			if err != nil {
				return nil, err
			}
			if all && !flag || !all && flag {
				decided = !all
			}
		}
		return decided, nil
	}
}

func not(values []any) (any, error) {
	flag, err := booleanArgument("not", values[0])
	if err != nil {
		return nil, err
	}
	return !flag, nil
}

func coalesce(values []any) (any, error) {
	for _, found := range values {
		if found != nil {
			return found, nil
		}
	}
	return nil, nil
}

// ordering is less(), lessOrEquals(), greater() or greaterOrEquals(): of two numbers, or
// two strings compared exactly; holds says whether an order of -1, 0 or 1 passes.
func ordering(name string, holds func(order int) bool) func([]any) (any, error) {
	return func(values []any) (any, error) {
		first, second := values[0], values[1]
		if isNumber(first) && isNumber(second) {
			order, ok := compareNumbers(first, second)
			return ok && holds(order), nil
		}
		a, aText := first.(string)
		b, bText := second.(string)
		if aText && bText {
			return holds(strings.Compare(a, b)), nil
		}
		return nil, failure("%s() compares two numbers or two strings, not %s", name, shapes(values))
	}
}

func equals(values []any) (any, error) { return equal(values[0], values[1]), nil }

// constant is a function of no arguments that gives found.
func constant(found any) function {
	return function{0, 0, func([]any) (any, error) { return found, nil }}
}

// textFunction is a function of one string.
func textFunction(name string, change func(string) string) function {
	return function{1, 1, func(values []any) (any, error) {
		text, err := textArgument(name, values[0])
		if err != nil {
			return nil, err
		}
		return change(text), nil
	}}
}

func stringFunction(values []any) (any, error) { return asText(values[0]), nil }

func createArray(values []any) (any, error) { return append([]any{}, values...), nil }

var functions = map[string]function{
	"add": {2, 2, arithmetic("add", func(a, b *big.Int) *big.Int { return new(big.Int).Add(a, b) },
		func(a, b float64) float64 { return a + b })},
	"and":             {0, -1, logic("and", true)},
	"array":           {1, 1, array},
	"base64":          {1, 1, base64Function},
	"base64tojson":    {1, 1, base64ToJSON},
	"base64tostring":  {1, 1, base64ToString},
	"bool":            {1, 1, boolFunction},
	"coalesce":        {0, -1, coalesce},
	"concat":          {0, -1, concat},
	"contains":        {2, 2, containsFunction},
	"createarray":     {0, -1, createArray},
	"createobject":    {0, -1, createObject},
	"div":             {2, 2, div},
	"empty":           {1, 1, empty},
	"endswith":        {2, 2, affix("endsWith", false)},
	"equals":          {2, 2, equals},
	"false":           constant(false),
	"first":           {1, 1, end("first", false)},
	"flatten":         {1, 1, flatten},
	"float":           {1, 1, floatFunction},
	"format":          {1, -1, format},
	"greater":         {2, 2, ordering("greater", func(order int) bool { return order > 0 })},
	"greaterorequals": {2, 2, ordering("greaterOrEquals", func(order int) bool { return order >= 0 })},
	"indexof":         {2, 2, indexOf},
	"int":             {1, 1, intFunction},
	"intersection":    {1, -1, intersection},
	"iprangecontains": {2, 2, ipRangeContains},
	"join":            {2, 2, join},
	"json":            {1, 1, jsonFunction},
	"last":            {1, 1, end("last", true)},
	"lastindexof":     {2, 2, lastIndexOf},
	"length":          {1, 1, length},
	"less":            {2, 2, ordering("less", func(order int) bool { return order < 0 })},
	"lessorequals":    {2, 2, ordering("lessOrEquals", func(order int) bool { return order <= 0 })},
	"max":             {0, -1, extreme("max", true)},
	"min":             {0, -1, extreme("min", false)},
	"mod":             {2, 2, mod},
	"mul": {2, 2, arithmetic("mul", func(a, b *big.Int) *big.Int { return new(big.Int).Mul(a, b) },
		func(a, b float64) float64 { return a * b })},
	"not":        {1, 1, not},
	"null":       constant(nil),
	"objectkeys": {1, 1, objectKeys},
	"or":         {0, -1, logic("or", false)},
	"padleft":    {2, 3, padLeft},
	"range":      {2, 2, rangeFunction},
	"replace":    {3, 3, replace},
	"skip":       {2, 2, slice("skip", true)},
	"split":      {2, 2, split},
	"startswith": {2, 2, affix("startsWith", true)},
	"string":     {1, 1, stringFunction},
	"sub": {2, 2, arithmetic("sub", func(a, b *big.Int) *big.Int { return new(big.Int).Sub(a, b) },
		func(a, b float64) float64 { return a - b })},
	"substring":            {2, 3, substring},
	"take":                 {2, 2, slice("take", false)},
	"tolower":              textFunction("toLower", strings.ToLower),
	"toupper":              textFunction("toUpper", strings.ToUpper),
	"trim":                 textFunction("trim", util.PythonStrip),
	"true":                 constant(true),
	"tryget":               {1, -1, tryGet},
	"union":                {0, -1, union},
	"uri":                  {2, 2, uri},
	"uricomponent":         {1, 1, uriComponent},
	"uricomponenttostring": {1, 1, uriComponentToString},
}

var scopedFunctions = map[string]scoped{
	"adddays":        {2, 2, func(_ Scope, values []any) (any, error) { return addDays(values) }},
	"current":        {0, -1, currentFunction},
	"field":          {1, 1, fieldFunction},
	"parameters":     {1, 1, parametersFunction},
	"policy":         {0, 0, func(scope Scope, _ []any) (any, error) { return scope.Policy(), nil }},
	"requestcontext": {0, 0, func(scope Scope, _ []any) (any, error) { return scope.RequestContext(), nil }},
	"resourcegroup":  {0, 0, func(scope Scope, _ []any) (any, error) { return scope.ResourceGroup() }},
	"subscription":   {0, 0, func(scope Scope, _ []any) (any, error) { return scope.Subscription() }},
	"utcnow":         {0, -1, utcNow},
}

func parametersFunction(scope Scope, values []any) (any, error) {
	name, err := textArgument("parameters", values[0])
	if err != nil {
		return nil, err
	}
	return scope.Parameter(name)
}

func fieldFunction(scope Scope, values []any) (any, error) {
	name, err := textArgument("field", values[0])
	if err != nil {
		return nil, err
	}
	return scope.Field(name)
}

func currentFunction(scope Scope, values []any) (any, error) {
	if len(values) == 0 {
		return scope.Current("", false)
	}
	name, err := textArgument("current", values[0])
	if err != nil {
		return nil, err
	}
	return scope.Current(name, true)
}

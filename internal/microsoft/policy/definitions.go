package policy

import (
	"fmt"
	"sort"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamlreader"
)

// Azure Policy definitions read from files, and the parameter values they are evaluated
// with.
//
// A file holds a definition in any of the shapes it is found in, as JSON or YAML: the
// whole definition, as the portal exports it, az policy definition show gives it, or a
// policy library keeps it ({"name": ..., "properties": {"policyRule": ...}}); its
// properties alone ({"mode": ..., "parameters": ..., "policyRule": ...}); or the rule
// alone ({"if": ..., "then": ...}).
//
// A definition without a mode is read as Indexed, as Azure reads it. Only the Resource
// Manager modes, All and Indexed, are evaluated: a resource provider mode
// (Microsoft.Kubernetes.Data) is evaluated by its provider, not by Resource Manager, and
// is refused by name.

// Placer is the line and column of a path in a document.
type Placer func(path value.Path) (line, column int, ok bool)

// Definition is a policy definition: its name, mode, parameters and rule, and where it
// came from.
type Definition struct {
	Name        string
	Rule        object
	Mode        string
	ModeGiven   bool
	DisplayName string
	ID          string
	// Parameters are each parameter's specification, by name, in the order written.
	Parameters object
	Source     string
	// locate is the line and column of a part of the rule, by its path under policyRule.
	locate func(path value.Path) string
}

// Where names the place of a part of the rule (keys and item numbers under policyRule) as
// file:line:column, or the file alone.
func (d *Definition) Where(path ...any) string {
	if d.locate == nil {
		return d.Source
	}
	return d.locate(path)
}

// spec is the specification of the parameter name, as written.
func (d *Definition) spec(name string) (object, bool) {
	held, ok := d.Parameters.Get(name)
	if !ok {
		return nil, false
	}
	found, _ := held.(object)
	return found, true
}

// LoadDefinition is the definition in the file path, named by its file when it has no
// name, or an Input error for a file that holds none.
func LoadDefinition(path string) (*Definition, error) {
	file, err := textfiles.Read(path)
	if err != nil {
		return nil, err
	}
	document, places, err := ReadDocument(file.Text, path)
	if err != nil {
		return nil, err
	}
	return DefinitionFrom(document, path, stemOf(path), places)
}

// DefinitionFrom is the definition document holds, in any of its shapes. places gives
// the line and column of a path in the document, for messages, or is nil.
func DefinitionFrom(document any, source, name string, places Placer) (*Definition, error) {
	shown := source
	if shown == "" {
		shown = "the definition"
	}
	data, ok := value.Normal(document).(object)
	if !ok {
		return nil, errs.Inputf("%s is not a JSON object", shown)
	}
	properties, prefix, err := ruleProperties(data, source)
	if err != nil {
		return nil, err
	}
	ruleOnly := prefix == nil
	var rule any = properties
	rulePrefix := value.Path{}
	if !ruleOnly {
		rule = get(properties, "policyRule")
		rulePrefix = append(prefix, "policyRule")
	}
	ruleObject, isObject := rule.(object)
	if !isObject || !ruleObject.Has("if") || !ruleObject.Has("then") {
		return nil, errs.Inputf("%s: the policy rule needs an if and a then", shown).
			WithHint(`a rule is {"if": {...condition...}, "then": {"effect": ...}}`)
	}
	var rawMode any
	if !ruleOnly {
		rawMode = get(properties, "mode")
	}
	mode, err := modeOf(rawMode, shown)
	if err != nil {
		return nil, err
	}
	parameters, err := parameterSpecs(get(properties, "parameters"), shown)
	if err != nil {
		return nil, err
	}
	definition := &Definition{
		Name: textOr(get(data, "name"), name), Rule: ruleObject, Mode: mode, ModeGiven: rawMode != nil,
		DisplayName: textOr(get(properties, "displayName"), ""), ID: textOr(get(data, "id"), ""),
		Parameters: parameters, Source: source,
	}
	if places != nil {
		definition.locate = locator(source, places, rulePrefix)
	}
	return definition, nil
}

// textOr is str() of found when it is truthy, else otherwise.
func textOr(found any, otherwise string) string {
	if truthy(found) {
		return pyStr(found)
	}
	return otherwise
}

// ruleProperties is the object that holds the rule and the path to it: the definition's
// properties, the definition itself, or a nil path for the rule alone.
func ruleProperties(document object, source string) (object, value.Path, error) {
	if nested, ok := get(document, "properties").(object); ok && nested.Has("policyRule") {
		return nested, value.Path{"properties"}, nil
	}
	if document.Has("policyRule") {
		return document, value.Path{}, nil
	}
	if document.Has("if") && document.Has("then") {
		return document, nil, nil
	}
	shown := source
	if shown == "" {
		shown = "the file"
	}
	return nil, nil, errs.Inputf("%s holds no policy rule", shown).
		WithHint("give a definition (its properties.policyRule), its properties (policyRule), or a rule (if and then)")
}

// The modes Resource Manager evaluates, by their names in lower case.
var modes = map[string]string{"all": "All", "indexed": "Indexed"}

func modeOf(raw any, shown string) (string, error) {
	if raw == nil {
		return "Indexed", nil
	}
	mode, ok := modes[strings.ToLower(pyStr(raw))]
	if !ok {
		return "", errs.Inputf("%s: mode %s is evaluated by its resource provider, not by Resource Manager", shown, pyRepr(raw)).
			WithHint("rules in the All and Indexed modes are the ones evaluated offline")
	}
	return mode, nil
}

func parameterSpecs(raw any, shown string) (object, error) {
	if raw == nil {
		return object{}, nil
	}
	written, ok := raw.(object)
	if !ok {
		return nil, errs.Inputf("%s: parameters is not an object", shown)
	}
	for _, pair := range written {
		if _, isObject := pair.Value.(object); !isObject {
			return nil, errs.Inputf("%s: parameter %s is not an object", shown, pair.Key)
		}
	}
	return written, nil
}

// locator names the place of a path under the rule as file:line:column, or the file
// alone when the path is not in it.
func locator(source string, places Placer, prefix value.Path) func(value.Path) string {
	return func(path value.Path) string {
		whole := append(append(value.Path{}, prefix...), path...)
		line, column, ok := places(whole)
		if !ok {
			return source
		}
		return fmt.Sprintf("%s:%d:%d", source, line, column)
	}
}

// ReadDocument is the first document in text, JSON or YAML (by the name source ends with,
// else JSON when it reads as JSON), and where each of its parts is written.
func ReadDocument(text, source string) (any, Placer, error) {
	lowered := strings.ToLower(source)
	if !strings.HasSuffix(lowered, ".yaml") && !strings.HasSuffix(lowered, ".yml") {
		parsed, err := jsontext.Parse(text, false)
		if err == nil {
			places, placesErr := jsontext.NewPlaces(text)
			placer := func(path value.Path) (int, int, bool) {
				if placesErr != nil {
					return 0, 0, false
				}
				return places.At(path, false, 0)
			}
			return value.Normal(parsed.Documents[0]), placer, nil
		}
		trimmed := strings.TrimLeftFunc(text, util.PythonSpace)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") || strings.HasSuffix(lowered, ".json") {
			return nil, nil, errs.Inputf("%s: %v", source, err)
		}
	}
	scanned := yamlreader.Scan(text)
	if scanned.Err != nil || scanned.Places == nil {
		return nil, nil, errs.Inputf("%s: %v", source, scanned.Err)
	}
	places := scanned.Places
	placer := func(path value.Path) (int, int, bool) {
		line, column := places.At(0, path, false)
		return line, column, true
	}
	return value.Normal(scanned.Documents[0]), placer, nil
}

// ParameterValue is a parameter's value given on the command line: JSON when it reads as
// JSON (an array, an object, a number, true or false), else text; always text for a
// String parameter.
func ParameterValue(text string, spec object) any {
	if strings.ToLower(textOf(spec, "type")) == "string" {
		return text
	}
	found, err := jsontext.Loads(text)
	if err != nil {
		return text
	}
	return value.Normal(found)
}

// ParameterArgument is the name and value of one NAME=VALUE given on the command line,
// the value read as ParameterValue reads it for the parameter of that name, or an Input
// error when it is not NAME=VALUE.
func ParameterArgument(pair string, definition *Definition) (string, any, error) {
	name, text, equals := strings.Cut(pair, "=")
	name = util.PythonStrip(name)
	if !equals || name == "" {
		return "", nil, errs.Inputf("--param takes NAME=VALUE, not %s", util.PythonRepr(pair))
	}
	spec, _ := get(definition.Parameters, name).(object)
	return name, ParameterValue(text, spec), nil
}

// GivenParameters is the parameter values in a document: {name: value}, Azure's
// {name: {"value": value}}, or either under a parameters key, as a parameter file or an
// assignment has them.
func GivenParameters(document any, source string) (object, error) {
	data := value.Normal(document)
	if nested, ok := get(data, "parameters").(object); ok {
		data = nested
	}
	written, ok := data.(object)
	if !ok {
		return nil, errs.Inputf("%s: parameter values are an object of names and values", source)
	}
	values := object{}
	for _, pair := range written {
		held := pair.Value
		if wrapped, isObject := held.(object); isObject && len(wrapped) == 1 && wrapped.Has("value") {
			held, _ = wrapped.Get("value")
		}
		values = values.Set(pair.Key, held)
	}
	return values, nil
}

// ResolveParameters is every parameter's value: given, else its default. It is an Input
// error for a value given for no parameter, a parameter with neither, or a value its type
// or allowed values refuse (compared exactly, as Azure does when it assigns the
// definition).
func ResolveParameters(definition *Definition, given object) (object, error) {
	if err := unknownParameters(definition, given); err != nil {
		return nil, err
	}
	chosen := map[string]any{}
	for _, pair := range given {
		chosen[fold(pair.Key)] = pair.Value
	}
	values := object{}
	missing := []string{}
	for _, name := range specNames(definition) {
		spec, _ := definition.spec(name)
		held, ok := chosen[fold(name)]
		if !ok {
			held, ok = spec.Get("defaultValue")
		}
		if !ok {
			missing = append(missing, name)
			continue
		}
		values = values.Set(name, held)
		if err := checkValue(definition.Name, name, spec, held); err != nil {
			return nil, err
		}
	}
	if len(missing) > 0 {
		return nil, errs.Inputf("%s needs a value for %s, which has no default", definition.Name, strings.Join(missing, ", ")).
			WithHint("give each with --param NAME=VALUE, or in a file with --params")
	}
	return values, nil
}

// specNames is the definition's parameter names, one for each name in any case (the last
// written of those, in the place of the first).
func specNames(definition *Definition) []string {
	index := map[string]int{}
	names := []string{}
	for _, pair := range definition.Parameters {
		key := fold(pair.Key)
		if at, seen := index[key]; seen {
			names[at] = pair.Key
			continue
		}
		index[key] = len(names)
		names = append(names, pair.Key)
	}
	return names
}

func unknownParameters(definition *Definition, given object) error {
	known := map[string]bool{}
	for _, pair := range definition.Parameters {
		known[fold(pair.Key)] = true
	}
	unknown := []string{}
	for _, pair := range given {
		if !known[fold(pair.Key)] {
			unknown = append(unknown, pair.Key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	names := strings.Join(definition.Parameters.Keys(), ", ")
	if names == "" {
		names = "none"
	}
	return errs.Inputf("%s has no parameter %s", definition.Name, strings.Join(unknown, ", ")).
		WithHint("its parameters: %s", names)
}

// parameterTypes says whether a value is of each parameter type, by its name in lower case.
var parameterTypes = map[string]func(any) bool{
	"string":   func(found any) bool { _, ok := found.(string); return ok },
	"array":    func(found any) bool { _, ok := found.([]any); return ok },
	"object":   func(found any) bool { _, ok := found.(object); return ok },
	"boolean":  func(found any) bool { _, ok := found.(bool); return ok },
	"integer":  isWhole,
	"float":    isNumber,
	"datetime": func(found any) bool { _, ok := found.(string); return ok },
}

func checkValue(definition, name string, spec object, found any) error {
	written, _ := spec.Get("type")
	if check, ok := parameterTypes[strings.ToLower(textOf(spec, "type"))]; ok && !check(found) {
		return errs.Inputf("%s: parameter %s is a %s, not %s", definition, name, pyStr(written), pyRepr(found))
	}
	allowed, ok := get(spec, "allowedValues").([]any)
	if !ok {
		return nil
	}
	refused := notAllowed(found, allowed)
	if len(refused) == 0 {
		return nil
	}
	verdict := "is not an allowed value"
	if len(refused) > 1 {
		verdict = "are not allowed values"
	}
	return errs.Inputf("%s: %s %s of %s", definition, listed(refused), verdict, name).
		WithHint("its allowed values, compared exactly: %s", listed(allowed))
}

// notAllowed is what of a value is not allowed. An Array parameter's allowed values are those
// of its items, so a list may hold any of them, and what is refused is each item that is not
// one. An empty list of allowed values limits nothing: definitions of Microsoft's own have one.
func notAllowed(found any, allowed []any) []any {
	if len(allowed) == 0 || contained(allowed, found) {
		return nil
	}
	items, isList := found.([]any)
	if !isList {
		return []any{found}
	}
	var refused []any
	for _, item := range items {
		if !contained(allowed, item) {
			refused = append(refused, item)
		}
	}
	return refused
}

// listed is values as a message lists them: each as JSON, with commas between.
func listed(values []any) string {
	shown := make([]string, len(values))
	for index, item := range values {
		shown[index] = jsontext.Dumps(item, 0)
	}
	return strings.Join(shown, ", ")
}

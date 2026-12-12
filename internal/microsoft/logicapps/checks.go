package logicapps

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/fieldpaths"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsonschema"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Offline checks on workflow definitions, against the contract Azure enforces. These are
// not matters of taste; each is something the resource provider rejects, or that deploys
// cleanly and fails when the workflow runs:
//
//   - Every declared parameter needs a value by deploy time, or the engine returns
//     InvalidTemplate. $connections is the exception a deployment tool generates.
//     SecureString and SecureObject should arrive as inputs, so a secret never lands in the
//     definition.
//   - A connection is referenced by an arbitrary key, and that key has to match the one
//     wired at deploy time; nothing checks it until a run fails.
//   - A native Workflow dispatch action's target is checked when the caller is written
//     (NestedWorkflowNotFound), so a caller deploys after the workflow it calls.
//   - The actions themselves, however nested: runAfter levels, the inputs each control and
//     data type needs, variable writes under a parallel Foreach and item() where nothing
//     binds it. Those rules are in action_checks.go.
//   - An expression Azure cannot read, or one calling a function the language does not
//     have, is refused when the workflow is saved (InvalidTemplate); each is placed at its
//     line in the file.
//   - Given a schema (WDLSchema), the definition is checked against it, each problem placed
//     at its line in the file. A value a Terraform template has yet to fill in is passed
//     over, as nothing can be said of it until it is.
//
// Nothing here touches the network.

// SecureTypes are the parameter types whose values must never be in a definition.
var SecureTypes = []string{"SecureString", "SecureObject"}

// Connections is the parameter a deployment tool generates from its connections input.
const Connections = "$connections"

var reference = regexp.MustCompile(`\$connections'\)\[\s*'([^']+)'\s*\]`)

// ParameterStatus is whether one declared parameter will have a value at deploy time, and
// from where: generated, supplied, default, wrapper, or none.
type ParameterStatus struct {
	Workflow    string `json:"workflow"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Secure      bool   `json:"secure"`
	Satisfied   bool   `json:"satisfied"`
	SatisfiedBy string `json:"satisfied_by"`
	Reason      string `json:"reason"`
	Source      string `json:"source"`
}

// Finding is something wrong with a definition: an error Azure rejects, or a warning. A
// problem with one value is placed at its Line and Column in the file (from 1); one with
// the definition as a whole has neither, and both are 0 (the Python's None, which is null
// when a finding is written as JSON).
type Finding struct {
	Workflow string `json:"workflow"`
	Severity string `json:"severity"`
	Rule     string `json:"rule"`
	Message  string `json:"message"`
	Source   string `json:"source"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
}

// Connection is a managed API connection a wrapper resolves, and how it authenticates.
type Connection struct {
	Workflow       string `json:"workflow"`
	Key            string `json:"key"`
	ConnectionName string `json:"connection_name"`
	ConnectionID   string `json:"connection_id"`
	ManagedAPIID   string `json:"managed_api_id"`
	Authentication string `json:"authentication"`
	Source         string `json:"source"`
}

// ManagedIdentity reports whether the connection signs in as the Logic App's managed
// identity.
func (c Connection) ManagedIdentity() bool { return c.Authentication == "ManagedServiceIdentity" }

// ConnectionReference is a $connections key the definition uses, where, and whether it is
// wired. Wired is nil for a bare definition: it carries no values, so whether the key
// resolves cannot be known from the file, and false would claim a fault not shown.
type ConnectionReference struct {
	Workflow string   `json:"workflow"`
	Key      string   `json:"key"`
	UsedBy   []string `json:"used_by"`
	Wired    *bool    `json:"wired"`
	Source   string   `json:"source"`
}

// DeployStep is a workflow's place in the deploy order: tier 0 first, then 1, and so on.
type DeployStep struct {
	Workflow  string   `json:"workflow"`
	Tier      int      `json:"tier"`
	DependsOn []string `json:"depends_on"`
	Source    string   `json:"source"`
}

// Difference is one JSON path where two definitions differ: changed, added (only in the
// second) or missing (only in the first).
type Difference struct {
	Path       string `json:"path"`
	Change     string `json:"change"`
	Reference  any    `json:"reference"`
	Difference any    `json:"difference"`
}

func verdictFor(document Document, name string, declaration yamltext.Ordered, secure, inWrapper bool, supplied []string) (bool, string, string) {
	switch {
	case name == Connections:
		return true, "generated", "generated by the deployment tool from its connections input"
	case slices.Contains(supplied, name):
		return true, "supplied", "supplied out of band as a deployment tool input"
	case has(declaration, "defaultValue"):
		return true, "default", "the declaration carries a defaultValue"
	case inWrapper && !secure:
		return true, "wrapper", "the " + document.Shape + " wrapper carries a value"
	case inWrapper && secure:
		return false, "none", "secure type: the wrapper's value is ignored on purpose; supply it as an input so the secret stays out of the definition"
	case document.Shape == "bare":
		return false, "none", "no defaultValue, and a bare definition has no wrapper values"
	}
	return false, "none", "no defaultValue, and the " + document.Shape + " wrapper has no value"
}

// ParameterStatuses is one record per declared parameter: satisfied, and by which source.
//
// A parameter is satisfied by being $connections (generated), by a name in supplied (a
// deployment tool's own parameters input), by a defaultValue, or by a value in the wrapper
// (never for a secure type, nor for a bare definition, whose parameters block is its
// declarations).
func ParameterStatuses(document Document, supplied []string) []ParameterStatus {
	var found []ParameterStatus
	for _, pair := range document.Declarations() {
		declaration := object(pair.Value)
		kind := text(declaration, "type")
		secure := slices.Contains(SecureTypes, kind)
		satisfied, by, reason := verdictFor(document, pair.Key, declaration, secure, has(document.ParameterValues, pair.Key), supplied)
		found = append(found, ParameterStatus{Workflow: document.Name, Name: pair.Key, Type: kind, Secure: secure, Satisfied: satisfied,
			SatisfiedBy: by, Reason: reason, Source: document.Source})
	}
	return found
}

// CheckOptions are what a deployment brings: parameters it supplies, connections it wires,
// and a trigger it calls back (nil for none: a trigger named "" is one the definition
// cannot have, as the Python has it). Schema, when there is one, is a schema to check the
// definition against too (WDLSchema).
type CheckOptions struct {
	Supplied        []string
	Connections     []string
	CallbackTrigger *string
	Schema          *jsonschema.Schema
}

// Check is every offline finding for document, errors first; with a Schema, what the
// definition breaks of it too (SchemaFindings).
//
// Errors (the deploy is rejected): a parameter with no value; a supplied parameter the
// definition does not declare; connections wired to a definition without a $connections
// declaration; a callback trigger the definition does not have; an action whose runAfter
// names itself or an action at another level; a control or data action missing what its
// type needs; item() or items() where no loop binds it; an expression Azure cannot read.
// Warnings (it deploys, then surprises you): no triggers; no actions; a $connections
// declaration with nothing wired to it; a variable written inside a parallel Foreach; a
// deprecated function.
func Check(document Document, opts CheckOptions) []Finding {
	var found []Finding
	add := func(severity, rule, message string) {
		found = append(found, Finding{Workflow: document.Name, Severity: severity, Rule: rule, Message: message, Source: document.Source})
	}
	for _, status := range ParameterStatuses(document, opts.Supplied) {
		if !status.Satisfied {
			add("error", "parameter-has-no-value", fmt.Sprintf("parameter %s (%s) has no value: %s", util.PythonRepr(status.Name),
				typeShown(document, status.Name), status.Reason))
		}
	}
	for _, name := range opts.Supplied {
		if !has(document.Declarations(), name) {
			add("error", "supplied-parameter-not-declared", fmt.Sprintf("parameter %s is supplied but not declared: the definition is "+
				"the contract, and values only fill it", util.PythonRepr(name)))
		}
	}
	declared := has(document.Declarations(), Connections)
	switch {
	case len(opts.Connections) > 0 && !declared:
		add("error", "connections-not-declared", fmt.Sprintf("%d connection(s) are wired, but the definition declares no $connections parameter",
			len(opts.Connections)))
	case len(opts.Connections) == 0 && declared:
		add("warning", "connections-unwired", "the definition declares $connections, but no connections are wired to it")
	}
	shapeFindings(document, opts.CallbackTrigger, add)
	found = append(found, ActionFindings(document)...)
	found = append(found, ExpressionFindings(document)...)
	if opts.Schema != nil {
		found = append(found, SchemaFindings(document, opts.Schema)...)
	}
	sort.SliceStable(found, func(a, b int) bool { return found[a].Severity == "error" && found[b].Severity != "error" })
	return found
}

// definitionAt is where the definition sits in a file of each shape.
var definitionAt = map[string]value.Path{
	"bare":      {},
	"code-view": {"definition"},
	"arm":       {"properties", "definition"},
}

// SchemaFindings is what the definition breaks of schema, each problem placed at the line
// and column of the value (or key) at fault in the file as written. A message names the
// value by its path in the definition. A value a Terraform template has yet to fill in is
// passed over.
func SchemaFindings(document Document, schema *jsonschema.Schema) []Finding {
	places := placesOf(document.Text)
	at := definitionAt[document.Shape]
	var found []Finding
	for _, problem := range schema.Check(document.Definition) {
		if holdsToken(document.Definition, problem.Path) {
			continue
		}
		found = append(found, placed(document, places, joined(at, problem.Path), problem.Key, problem.Severity, problem.Rule, problem.Message))
	}
	return found
}

// ActionFindings is what is wrong with the definition's actions, however nested
// (ActionProblems), each placed at the action, the runAfter entry or the value at fault in
// the file as written.
func ActionFindings(document Document) []Finding {
	problems := ActionProblems(document.Actions())
	if len(problems) == 0 {
		return nil
	}
	places := placesOf(document.Text)
	at := definitionAt[document.Shape].With("actions")
	var found []Finding
	for _, problem := range problems {
		found = append(found, placed(document, places, joined(at, problem.Path), problem.Key, problem.Severity, problem.Rule, problem.Message))
	}
	return found
}

// ExpressionFindings is what Azure would refuse of the expressions in the definition's
// triggers, actions and outputs (ExpressionProblems): one it cannot read, a function the
// language does not have. Each is placed at its value in the file as written, and named by
// its path in the definition. An action's description and metadata are notes, not
// evaluated, so are passed over.
func ExpressionFindings(document Document) []Finding {
	type refused struct {
		path    value.Path
		problem ExpressionProblem
	}
	var problems []refused
	for _, held := range expressionValues(document.Definition) {
		for _, problem := range ExpressionProblems(held.text) {
			problems = append(problems, refused{held.path, problem})
		}
	}
	if len(problems) == 0 {
		return nil
	}
	places := placesOf(document.Text)
	at := definitionAt[document.Shape]
	var found []Finding
	for _, item := range problems {
		message := subject(item.path) + ": " + item.problem.Message
		found = append(found, placed(document, places, joined(at, item.path), false, item.problem.Severity, item.problem.Rule, message))
	}
	return found
}

// placed is a finding for document about the value at path in its file (its key, with
// key), placed there when places knows where that is.
func placed(document Document, places *jsontext.Places, path value.Path, key bool, severity, rule, message string) Finding {
	line, column := placeOf(places, path, key)
	return Finding{Workflow: document.Name, Severity: severity, Rule: rule, Message: message, Source: document.Source, Line: line, Column: column}
}

// joined is one path followed by another, as a new path.
func joined(first, second value.Path) value.Path {
	whole := make(value.Path, 0, len(first)+len(second))
	return append(append(whole, first...), second...)
}

// expression is a string that holds an expression, with its path in the definition.
type expression struct {
	path value.Path
	text string
}

// expressionValues is each string in the triggers, actions and outputs that holds an
// expression, with its path in the definition.
func expressionValues(definition yamltext.Ordered) []expression {
	var found []expression
	for _, section := range []string{"triggers", "actions"} {
		if steps, ok := get(definition, section).(yamltext.Ordered); ok {
			stepExpressions(steps, value.Path{section}, &found)
		}
	}
	stringExpressions(get(definition, "outputs"), value.Path{"outputs"}, &found)
	return found
}

// stepExpressions adds the expressions of each trigger or action in steps, and of the
// actions inside a loop, a condition and its else, a switch's cases and default, and a
// scope.
func stepExpressions(steps yamltext.Ordered, path value.Path, found *[]expression) {
	for _, named := range steps {
		step, ok := named.Value.(yamltext.Ordered)
		if !ok {
			continue
		}
		for _, pair := range step {
			place := path.With(named.Key).With(pair.Key)
			inside, isObject := pair.Value.(yamltext.Ordered)
			switch {
			case pair.Key == "description" || pair.Key == "metadata":
			case pair.Key == "else" || pair.Key == "default":
				branchExpressions(pair.Value, place, found)
			case pair.Key == "cases" && isObject:
				for _, branch := range inside {
					branchExpressions(branch.Value, place.With(branch.Key), found)
				}
			case pair.Key == "actions" && isObject:
				stepExpressions(inside, place, found)
			default:
				stringExpressions(pair.Value, place, found)
			}
		}
	}
}

// branchExpressions adds the expressions of an else, a default or a case: its actions as
// actions, and whatever else it holds as values.
func branchExpressions(branch any, path value.Path, found *[]expression) {
	held, ok := branch.(yamltext.Ordered)
	if !ok {
		return
	}
	for _, pair := range held {
		if actions, isObject := pair.Value.(yamltext.Ordered); pair.Key == "actions" && isObject {
			stepExpressions(actions, path.With(pair.Key), found)
			continue
		}
		stringExpressions(pair.Value, path.With(pair.Key), found)
	}
}

// stringExpressions adds each string in found that holds an expression, however deep.
func stringExpressions(held any, path value.Path, found *[]expression) {
	switch inside := held.(type) {
	case string:
		if IsExpression(inside) {
			*found = append(*found, expression{path, inside})
		}
	case yamltext.Ordered:
		for _, pair := range inside {
			stringExpressions(pair.Value, path.With(pair.Key), found)
		}
	case []any:
		for index, item := range inside {
			stringExpressions(item, path.With(index), found)
		}
	}
}

// subject is the path to a value in the definition, written as the get commands read one.
func subject(path value.Path) string {
	written := ""
	for _, step := range path {
		if index, ok := step.(int); ok {
			written = fmt.Sprintf("%s[%d]", written, index)
			continue
		}
		key, _ := step.(string)
		written = fieldpaths.KeyPath(written, key)
	}
	return written
}

// placesOf is where each value of a file is, its template tokens blanked where they
// stand; nil when that is not JSON (a token across lines inside a string).
//
// The Python gives up the same way where a key cannot be read. jsontext also refuses text
// in which a bracket closes nothing, where the Python would stop with an IndexError it
// does not mean to: no definition that Parse reads has been found to get there, and
// nothing would be placed here if one did.
func placesOf(text string) *jsontext.Places {
	places, err := jsontext.NewPlaces(TokenSafeJSONSameLength(text))
	if err != nil {
		return nil
	}
	return places
}

// placeOf is the line and column of the value at path (of its key, with key), or 0 and 0
// when nothing is known of where it is.
func placeOf(places *jsontext.Places, path value.Path, key bool) (int, int) {
	if places == nil {
		return 0, 0
	}
	line, column, ok := places.At(path, key, 0)
	if !ok {
		return 0, 0
	}
	return line, column
}

// holdsToken reports whether the value at path, or a key on the way to it, is a Terraform
// token.
func holdsToken(definition any, path value.Path) bool {
	node := definition
	for _, step := range path {
		if key, ok := step.(string); ok && strings.Contains(key, TokenMark) {
			return true
		}
		inside, ok := stepInto(node, step)
		if !ok {
			return false
		}
		node = inside
	}
	held, ok := node.(string)
	return ok && strings.Contains(held, TokenMark)
}

// stepInto is node[step] as Python reads it, and whether there is one: an object's value
// by its key, and a list's item or a string's character by its number.
func stepInto(node, step any) (any, bool) {
	switch held := node.(type) {
	case yamltext.Ordered:
		key, isKey := step.(string)
		if !isKey {
			return nil, false
		}
		return held.Get(key)
	case []any:
		if index, ok := indexIn(step, len(held)); ok {
			return held[index], true
		}
	case string:
		characters := []rune(held)
		if index, ok := indexIn(step, len(characters)); ok {
			return string(characters[index]), true
		}
	}
	return nil, false
}

// indexIn is step as an index into something length long, counted from the end when it
// is negative, and whether it is one.
func indexIn(step any, length int) (int, bool) {
	index, ok := step.(int)
	if !ok {
		return 0, false
	}
	if index < 0 {
		index += length
	}
	return index, index >= 0 && index < length
}

// typeShown is a declared parameter's type as a message shows it: the text it is given
// as, which may be empty, and None (as the Python writes having none) when it is given no
// type, or one that is not text.
func typeShown(document Document, name string) string {
	kind, isText := get(get(document.Declarations(), name), "type").(string)
	if !isText {
		return "None"
	}
	return kind
}

func shapeFindings(document Document, callback *string, add func(severity, rule, message string)) {
	var triggers []string
	for _, pair := range document.Triggers() {
		triggers = append(triggers, pair.Key)
	}
	if len(triggers) == 0 {
		add("warning", "no-trigger", "the definition has no triggers, so nothing can start it")
	}
	if callback != nil && !slices.Contains(triggers, *callback) {
		listed := strings.Join(triggers, ", ")
		if listed == "" {
			listed = "none"
		}
		add("error", "callback-trigger-not-found", fmt.Sprintf("callback trigger %s is not in the definition (triggers: %s)", util.PythonRepr(*callback), listed))
	}
	if len(document.Actions()) == 0 {
		add("warning", "no-actions", "the definition has no actions, so it does nothing when it runs")
	}
}

// ConnectionsOf is the connections a wrapper resolves; none for a bare definition.
func ConnectionsOf(document Document) []Connection {
	var found []Connection
	for _, pair := range object(get(get(document.ParameterValues, Connections), "value")) {
		detail := object(pair.Value)
		name := text(detail, "connectionName")
		if name == "" {
			name = pair.Key
		}
		found = append(found, Connection{Workflow: document.Name, Key: pair.Key, ConnectionName: name, ConnectionID: text(detail, "connectionId"),
			ManagedAPIID: text(detail, "id"), Authentication: text(get(get(detail, "connectionProperties"), "authentication"), "type"),
			Source: document.Source})
	}
	return found
}

// ConnectionReferences is each $connections key the definition uses, from triggers and
// nested actions. Triggers count: a Sentinel incident trigger reaches for a connection key
// exactly as an action does.
func ConnectionReferences(document Document) []ConnectionReference {
	var wired map[string]bool
	if document.Shape != "bare" && document.ParameterValues != nil {
		if value := object(get(get(document.ParameterValues, Connections), "value")); value != nil {
			wired = map[string]bool{}
			for _, pair := range value {
				wired[pair.Key] = true
			}
		}
	}
	type used struct {
		path   string
		inputs any
	}
	var nodes []used
	for _, pair := range document.Triggers() {
		nodes = append(nodes, used{"triggers/" + pair.Key, get(pair.Value, "inputs")})
	}
	for _, node := range ActionNodes(document.Actions(), "") {
		nodes = append(nodes, used{node.Path, get(node.Action, "inputs")})
	}
	var keys []string
	usage := map[string][]string{}
	for _, node := range nodes {
		if node.inputs == nil {
			continue
		}
		for _, match := range reference.FindAllStringSubmatch(jsontext.Dumps(node.inputs, 0), -1) {
			if _, seen := usage[match[1]]; !seen {
				keys = append(keys, match[1])
			}
			if !slices.Contains(usage[match[1]], node.path) {
				usage[match[1]] = append(usage[match[1]], node.path)
			}
		}
	}
	found := make([]ConnectionReference, len(keys))
	for index, key := range keys {
		var state *bool
		if wired != nil {
			value := wired[key]
			state = &value
		}
		found[index] = ConnectionReference{Workflow: document.Name, Key: key, UsedBy: usage[key], Wired: state, Source: document.Source}
	}
	return found
}

// DeployOrder is the order a set of workflows must deploy in, from their dispatch actions.
//
// Only a native Workflow dispatch action makes a dependency, since only its target is
// resolved when the caller is written: a workflow that merely names a sibling does not.
// Tier 0 dispatches to nothing in the set; each other workflow is one tier above the
// highest it calls. A cycle is an error.
func DeployOrder(documents []Document) ([]DeployStep, error) {
	byName := map[string]Document{}
	var names []string
	for _, document := range documents {
		name := document.Name
		if name == "" {
			name = document.Source
		}
		if _, seen := byName[name]; seen {
			return nil, errs.Inputf("two definitions are both called %s", util.PythonRepr(name))
		}
		byName[name] = document
		names = append(names, name)
	}
	depends := map[string][]string{}
	for _, name := range names {
		depends[name] = dispatchTargets(byName[name], name, names)
	}
	tiers := map[string]int{}
	remaining := slices.Clone(names)
	for tier := 0; len(remaining) > 0; tier++ {
		var ready []string
		for _, name := range remaining {
			if allIn(depends[name], tiers) {
				ready = append(ready, name)
			}
		}
		if len(ready) == 0 {
			sort.Strings(remaining)
			return nil, errs.Inputf("no deploy order exists: these workflows dispatch to each other in a cycle: %s", strings.Join(remaining, ", "))
		}
		for _, name := range ready {
			tiers[name] = tier
			remaining = slices.DeleteFunc(remaining, func(item string) bool { return item == name })
		}
	}
	sorted := slices.Clone(names)
	sort.SliceStable(sorted, func(a, b int) bool {
		if tiers[sorted[a]] != tiers[sorted[b]] {
			return tiers[sorted[a]] < tiers[sorted[b]]
		}
		return sorted[a] < sorted[b]
	})
	steps := make([]DeployStep, len(sorted))
	for index, name := range sorted {
		steps[index] = DeployStep{Workflow: name, Tier: tiers[name], DependsOn: depends[name], Source: byName[name].Source}
	}
	return steps, nil
}

func allIn(names []string, tiers map[string]int) bool {
	for _, name := range names {
		if _, done := tiers[name]; !done {
			return false
		}
	}
	return true
}

func dispatchTargets(document Document, name string, siblings []string) []string {
	var targets []string
	for _, node := range ActionNodes(document.Actions(), "") {
		if text(node.Action, "type") != "Workflow" {
			continue
		}
		if id := text(get(get(get(node.Action, "inputs"), "host"), "workflow"), "id"); id != "" {
			targets = append(targets, lower(id))
		}
	}
	found := []string{}
	for _, sibling := range siblings {
		if sibling == name {
			continue
		}
		if slices.ContainsFunc(targets, func(target string) bool { return strings.HasSuffix(target, "/workflows/"+lower(sibling)) }) {
			found = append(found, sibling)
		}
	}
	return found
}

// Compare is the JSON paths where two definitions differ, after unwrapping both.
// Unwrapping first means a code view export compares cleanly with an ARM GET of the same
// workflow, and a rendered template with what is deployed: drift review as a diff.
func Compare(reference, difference Document, parameterValues bool) []Difference {
	var found []Difference
	walk(orNil(reference.Definition), orNil(difference.Definition), "definition", &found)
	if parameterValues {
		walk(orNil(reference.ParameterValues), orNil(difference.ParameterValues), "parameters", &found)
	}
	return found
}

func orNil(value yamltext.Ordered) any {
	if value == nil {
		return nil
	}
	return value
}

func walk(left, right any, path string, found *[]Difference) {
	switch {
	case left == nil && right == nil:
		return
	case left == nil:
		*found = append(*found, Difference{path, "added", left, right})
		return
	case right == nil:
		*found = append(*found, Difference{path, "missing", left, right})
		return
	}
	leftObject, leftIsObject := left.(yamltext.Ordered)
	rightObject, rightIsObject := right.(yamltext.Ordered)
	if leftIsObject && rightIsObject {
		keys := map[string]bool{}
		for _, pair := range append(slices.Clone(leftObject), rightObject...) {
			keys[pair.Key] = true
		}
		var sorted []string
		for key := range keys {
			sorted = append(sorted, key)
		}
		sort.Strings(sorted)
		for _, key := range sorted {
			walk(get(leftObject, key), get(rightObject, key), path+"."+key, found)
		}
		return
	}
	leftList, leftIsList := left.([]any)
	rightList, rightIsList := right.([]any)
	if leftIsList && rightIsList {
		for index := 0; index < max(len(leftList), len(rightList)); index++ {
			var a, b any
			if index < len(leftList) {
				a = leftList[index]
			}
			if index < len(rightList) {
				b = rightList[index]
			}
			walk(a, b, fmt.Sprintf("%s[%d]", path, index), found)
		}
		return
	}
	if jsontext.Dumps(sortedValue(left), 0) != jsontext.Dumps(sortedValue(right), 0) {
		*found = append(*found, Difference{path, "changed", left, right})
	}
}

// sortedValue is value with every object's keys sorted, as json.dumps(sort_keys=True).
func sortedValue(value any) any {
	switch v := value.(type) {
	case yamltext.Ordered:
		copied := make(map[string]any, len(v))
		for _, pair := range v {
			copied[pair.Key] = sortedValue(pair.Value)
		}
		return copied
	case []any:
		items := make([]any, len(v))
		for index, item := range v {
			items[index] = sortedValue(item)
		}
		return items
	}
	return value
}

// WithParameterDefaults is the definition with each wrapper value copied onto its
// declaration as a default, and how many were added. That makes an export deployable on
// its own. $connections is left for the deployment tool to generate, and secure types are
// never copied: writing a secret into the definition is what they exist to avoid. The
// result carries the SOURCE estate's values; RewriteReferences re-points them.
func WithParameterDefaults(document Document, force bool) (yamltext.Ordered, int, error) {
	if document.Shape == "bare" {
		return nil, 0, errs.Inputf("%s is a bare definition: it has declarations but no values to copy", document.Source)
	}
	definition := copyOrdered(document.Definition)
	added := 0
	for index, pair := range definition {
		if pair.Key != "parameters" {
			continue
		}
		declarations := object(pair.Value)
		for at, declared := range declarations {
			declaration := object(declared.Value)
			if declared.Key == Connections || declaration == nil || slices.Contains(SecureTypes, text(declaration, "type")) ||
				(has(declaration, "defaultValue") && !force) {
				continue
			}
			entry := object(get(document.ParameterValues, declared.Key))
			if value, ok := entry.Get("value"); ok {
				declarations[at].Value = setKey(declaration, "defaultValue", copyValue(value))
				added++
			}
		}
		definition[index].Value = declarations
	}
	return definition, added, nil
}

// setKey is object with key set to value: in its place when it is there, else added last.
func setKey(object yamltext.Ordered, key string, value any) yamltext.Ordered {
	for index, pair := range object {
		if pair.Key == key {
			object[index].Value = value
			return object
		}
	}
	return append(object, yamltext.Pair{Key: key, Value: value})
}

func copyOrdered(value yamltext.Ordered) yamltext.Ordered {
	copied, _ := copyValue(value).(yamltext.Ordered)
	return copied
}

func copyValue(value any) any {
	switch v := value.(type) {
	case yamltext.Ordered:
		copied := make(yamltext.Ordered, len(v))
		for index, pair := range v {
			copied[index] = yamltext.Pair{Key: pair.Key, Value: copyValue(pair.Value)}
		}
		return copied
	case []any:
		items := make([]any, len(v))
		for index, item := range v {
			items[index] = copyValue(item)
		}
		return items
	}
	return value
}

// RewriteReferences is text with each literal find and replace applied, in the order
// given. Estate-specific references (subscription ids, resource group and connection
// names, instance URLs) live in the serialised JSON, so rewriting the text keeps
// everything else byte-identical. Put the most specific replacement first.
func RewriteReferences(source string, replacements [][2]string) (string, error) {
	for _, replacement := range replacements {
		if replacement[0] == "" {
			return "", errs.Inputf("a replacement needs something to find")
		}
		source = strings.ReplaceAll(source, replacement[0], replacement[1])
	}
	return source, nil
}

package logicapps

import (
	"errors"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Running a workflow definition offline, to see what its expressions produce.
//
// Each collection of actions runs in runAfter order, an action whose runAfter is not met
// is Skipped, and containers run their branches (If, Switch), loops (Foreach, Until) and
// scopes. Compose, Parse JSON, Filter array, Select, Wait, Terminate and the variable
// actions are modelled. Anything that would reach the network (Http, ApiConnection, a
// Workflow call) needs a mock: the result it gives instead, which may say it Failed, so a
// failure handler's own expressions get run too. Any action can be mocked, whatever its
// type. Loops run one pass at a time, so the variable races a parallel Foreach can have
// are not reproduced (Check warns of those).
//
// The actions in a branch not taken (an If's other branch, a Switch's other cases), and
// everything inside a Skipped action, are Skipped too, as Azure's run history shows them,
// so an expression can read them. They are not steps, since they never ran.
//
// A collection Fails when one of its actions Failed or TimedOut and no action ran after
// that failure to handle it; otherwise it Succeeds. The run's status is its top level's,
// or what a Terminate says.

// Statuses are the statuses an action can end with, and so the ones a mock can give.
var Statuses = []string{"Succeeded", "Failed", "Skipped", "TimedOut"}

// Step is one action as it ran, in the order each finished: a loop's actions once a pass.
// Action is its path through its containers. Inputs and Outputs are nil when it had none,
// and hold values as a document holds them (see Parse): every number a json.Number, a
// float spelt as Python writes it (3.0), so that jsontext and encoding/json both write a
// step as the Python does; only NaN and the infinities are float64.
type Step struct {
	Action  string
	Type    string
	Status  string
	Inputs  any
	Outputs any
}

// Simulation is a whole offline run: the workflow, how it ended, and every step.
type Simulation struct {
	Workflow string
	Status   string
	Steps    []Step
}

// SimulateOptions are what a run is given. Trigger is the trigger body; Parameters
// override the definition's own values (see ParameterValues); Mocks give, by action name,
// the results that action returns instead of running, one per run of it (the last
// repeats). A result is {"status": ..., "outputs": ...}; status defaults to Succeeded.
// Now is what utcNow() gives.
type SimulateOptions struct {
	Trigger    any
	Parameters yamltext.Ordered
	Mocks      map[string][]yamltext.Ordered
	Now        *time.Time
}

// Simulate runs document offline and returns every step. The error is an
// *EvaluationError on the first expression the engine would fail on.
func Simulate(document Document, options SimulateOptions) (Simulation, error) {
	status, taken, err := simulate(document, options)
	if err != nil {
		return Simulation{}, err
	}
	steps := make([]Step, len(taken))
	for position, step := range taken {
		inputs, err := plain(step.inputs)
		if err != nil {
			return Simulation{}, err
		}
		outputs, err := plain(step.outputs)
		if err != nil {
			return Simulation{}, err
		}
		steps[position] = Step{Action: step.action, Type: step.kind, Status: step.status, Inputs: inputs, Outputs: outputs}
	}
	return Simulation{Workflow: document.Name, Status: status, Steps: steps}, nil
}

// simulate runs document, and gives how the run ended and each step with its values as
// the evaluator holds them.
func simulate(document Document, options SimulateOptions) (status string, steps []taken, err error) {
	defer rescue(&err)
	if unknown := unknownMocks(document, options.Mocks); len(unknown) > 0 {
		return "", nil, evaluationError("a mock for an action the definition does not have: %s", reprNames(unknown))
	}
	values := adopt(ParameterValues(document)).(*dict)
	for _, pair := range options.Parameters {
		values.set(pair.Key, adopt(pair.Value))
	}
	evaluator := NewEvaluator(State{Now: options.Now, WorkflowName: document.Name})
	evaluator.trigger, evaluator.parameters = adopt(options.Trigger), values
	run := &runner{evaluator: evaluator, mocks: map[string]*list{}, calls: map[string]int{}}
	for name, results := range options.Mocks {
		adopted := make([]any, len(results))
		for position, result := range results {
			adopted[position] = adopt(result)
		}
		run.mocks[name] = newList(adopted)
	}
	status, err = run.collection(adopt(document.Actions()), "", nil)
	var stop *terminated
	if errors.As(err, &stop) {
		status, err = stop.status, nil
	}
	return status, run.steps, err
}

// unknownMocks are the mocks given for actions the definition does not have, sorted.
func unknownMocks(document Document, mocks map[string][]yamltext.Ordered) []string {
	names := map[string]bool{}
	for _, node := range ActionNodes(document.Actions(), "") {
		names[node.Name] = true
	}
	unknown := []string{}
	for name := range mocks {
		if !names[name] {
			unknown = append(unknown, name)
		}
	}
	sort.Strings(unknown)
	return unknown
}

// ParameterValues is each parameter's value as a run sees it: the wrapper's value, else
// the default.
func ParameterValues(document Document) yamltext.Ordered {
	values := yamltext.Ordered{}
	for _, pair := range document.Declarations() {
		if has(pair.Value, "defaultValue") {
			values = values.Set(pair.Key, get(pair.Value, "defaultValue"))
		}
	}
	for _, pair := range document.ParameterValues {
		if has(pair.Value, "value") {
			values = values.Set(pair.Key, get(pair.Value, "value"))
		}
	}
	return values
}

// terminated is a Terminate action having run: the whole run stops, with its status.
type terminated struct{ status string }

func (t *terminated) Error() string { return t.status }

// taken is one step as the run holds it, its values the evaluator's own.
type taken struct {
	action, kind, status string
	inputs, outputs      any
}

// runner runs collections of actions, keeping each result for later expressions to read.
type runner struct {
	evaluator *Evaluator
	mocks     map[string]*list
	calls     map[string]int
	steps     []taken
}

// handler runs one action and gives its result: its status and, when it has any, its
// inputs and outputs.
type handler func(r *runner, name, path string, action *dict) (*dict, error)

var handlers map[string]handler

func init() {
	handlers = map[string]handler{
		"compose":   (*runner).compose,
		"parsejson": (*runner).parseJSON,
		"query":     (*runner).query,
		"select":    (*runner).project,
		"wait": func(*runner, string, string, *dict) (*dict, error) {
			return result("Succeeded"), nil
		},
		"terminate":              (*runner).terminate,
		"if":                     (*runner).ifElse,
		"switch":                 (*runner).choose,
		"scope":                  (*runner).scope,
		"foreach":                (*runner).foreach,
		"until":                  (*runner).until,
		"initializevariable":     (*runner).initialize,
		"setvariable":            (*runner).set,
		"appendtoarrayvariable":  (*runner).appendToArray,
		"appendtostringvariable": (*runner).appendToString,
		"incrementvariable": func(r *runner, _, _ string, action *dict) (*dict, error) {
			return r.stepBy(action, 1)
		},
		"decrementvariable": func(r *runner, _, _ string, action *dict) (*dict, error) {
			return r.stepBy(action, -1)
		},
	}
}

// result is an action's result with the status given, to add inputs and outputs to.
func result(status string) *dict {
	found := &dict{}
	found.set("status", status)
	return found
}

// and is the result with one more entry.
func (d *dict) and(key string, value any) *dict {
	d.set(key, value)
	return d
}

// at is a dict's value at a text key, or nil: Python's dict.get(key).
func (d *dict) at(key string) any {
	found, _ := d.get(key)
	return found
}

// mapping is value when it is a dict, else an empty one.
func mapping(found any) *dict {
	if object, ok := found.(*dict); ok {
		return object
	}
	return &dict{}
}

// listed is value's items when it is a list, else none.
func listed(found any) []any {
	if array, ok := found.(*list); ok {
		return array.items
	}
	return nil
}

// textAt is a dict's value at key as text: empty when it is missing or null, else str()
// of it.
func textAt(object *dict, key string) string {
	found := object.at(key)
	if found == nil {
		return ""
	}
	return str(found)
}

// member is one action of a collection, by name.
type member struct {
	name   string
	action *dict
}

// collection runs one collection in runAfter order, and says whether it Succeeded or
// Failed. owner is the container it belongs to (nil for none), whose result() then lists
// it.
func (r *runner) collection(actions any, prefix string, owner *string) (string, error) {
	members := []member{}
	source := mapping(actions)
	for position, key := range source.keys {
		if action, ok := source.values[position].(*dict); ok {
			members = append(members, member{str(key), action})
		}
	}
	if owner != nil {
		r.hold(*owner, members)
	}
	order, err := runOrder(members)
	if err != nil {
		return "", err
	}
	for _, next := range order {
		path := next.name
		if prefix != "" {
			path = prefix + "/" + next.name
		}
		if r.ready(next.action, members) {
			if err := r.run(next.name, path, next.action); err != nil {
				return "", err
			}
		} else {
			r.record(next.name, path, next.action, result("Skipped"))
			r.skipInside(next.action)
		}
	}
	return r.outcome(members), nil
}

// hold adds a collection's actions to those its owner holds, each named once.
func (r *runner) hold(owner string, members []member) {
	names := []any{}
	if at := r.evaluator.scopes.find(owner); at >= 0 {
		names = append(names, listed(r.evaluator.scopes.values[at])...)
	}
	for _, found := range members {
		if has, _ := within(found.name, &list{items: names}); !has {
			names = append(names, found.name)
		}
	}
	r.evaluator.scopes.set(owner, newList(names))
}

func isMember(members []member, name any) *dict {
	for _, found := range members {
		if found.name == name {
			return found.action
		}
	}
	return nil
}

// statusOf is the status of an action that has run, in lower case.
func (r *runner) statusOf(name string) string {
	found, _ := r.evaluator.results.get(name)
	return util.ASCIILower(str(mapping(found).at("status")))
}

// allows reports whether a runAfter entry's list of statuses holds status (lower case).
func allows(allowed any, status string) bool {
	for _, item := range listed(allowed) {
		if util.ASCIILower(str(item)) == status {
			return true
		}
	}
	return false
}

func (r *runner) ready(action *dict, members []member) bool {
	after := mapping(action.at("runAfter"))
	for position, before := range after.keys {
		if isMember(members, before) == nil {
			continue
		}
		if !allows(after.values[position], r.statusOf(str(before))) {
			return false
		}
	}
	return true
}

func (r *runner) run(name, path string, action *dict) error {
	kind := textAt(action, "type")
	run, found := handlers[util.ASCIILower(kind)]
	_, mocked := r.mocks[name]
	if mocked {
		run, found = (*runner).mocked, true
	}
	if !found {
		if kind == "" {
			kind = "typeless"
		}
		return evaluationError("a %s action cannot run offline", kind).hinted("give " + name + " a mock result").in(path)
	}
	outcome, err := run(r, name, path, action)
	if err != nil {
		var fault *EvaluationError
		if errors.As(err, &fault) && !fault.located {
			return fault.in(path)
		}
		return err
	}
	r.record(name, path, action, outcome)
	if util.ASCIILower(kind) == "terminate" && !mocked {
		status := "Failed"
		if said := mapping(outcome.at("inputs")).at("runStatus"); truthy(said) {
			status = str(said)
		}
		return &terminated{status}
	}
	return nil
}

func (r *runner) record(name, path string, action, outcome *dict) {
	kept := &dict{}
	kept.set("name", name)
	for position, key := range outcome.keys {
		kept.set(key, outcome.values[position])
	}
	r.evaluator.results.set(name, kept)
	r.steps = append(r.steps, taken{
		action: path, kind: textAt(action, "type"), status: str(outcome.at("status")),
		inputs: outcome.at("inputs"), outputs: outcome.at("outputs"),
	})
}

// Actions given their result ----------------------------------------------------------------

func (r *runner) mocked(name, _ string, action *dict) (*dict, error) {
	inputs := action.at("inputs")
	if strings.HasPrefix(util.ASCIILower(textAt(action, "type")), "apiconnection") {
		// The host is the connection's wiring, not content: leave it unevaluated.
		source, kept := mapping(inputs), &dict{}
		for position, key := range source.keys {
			if !equal(key, "host") {
				kept.set(key, source.values[position])
			}
		}
		inputs = kept
	}
	evaluated, err := r.evaluator.value(inputs)
	if err != nil {
		return nil, err
	}
	results := r.mocks[name].items
	position := r.calls[name]
	r.calls[name] = position + 1
	if len(results) == 0 {
		return nil, raise("IndexError", "list index out of range")
	}
	mock := mapping(results[min(position, len(results)-1)])
	var said any = "Succeeded"
	if given, ok := mock.get("status"); ok {
		said = given
	}
	status, err := mockStatus(said)
	if err != nil {
		return nil, err
	}
	outcome := result(status).and("inputs", evaluated)
	if outputs, ok := mock.get("outputs"); ok {
		outcome.set("outputs", outputs)
	}
	return outcome, nil
}

// mockStatus is the status a mock gives, as one of Statuses, in whatever case it was
// written.
func mockStatus(said any) (string, error) {
	for _, status := range Statuses {
		if util.ASCIILower(str(said)) == util.ASCIILower(status) {
			return status, nil
		}
	}
	return "", evaluationError("a mock's status is one of %s, not %s", strings.Join(Statuses, ", "), repr(said))
}

// Data actions ------------------------------------------------------------------------------

func (r *runner) compose(_, _ string, action *dict) (*dict, error) {
	value, err := r.evaluator.value(action.at("inputs"))
	if err != nil {
		return nil, err
	}
	return result("Succeeded").and("inputs", value).and("outputs", value), nil
}

func (r *runner) parseJSON(_, _ string, action *dict) (*dict, error) {
	content, err := r.evaluator.value(mapping(action.at("inputs")).at("content"))
	if err != nil {
		return nil, err
	}
	if text, ok := content.(string); ok {
		if content, err = loads(text); err != nil {
			var fault *Unhandled
			if errors.As(err, &fault) && fault.Exception == "ValueError" {
				return nil, evaluationError("Parse JSON content is not JSON: %s", fault.Message)
			}
			return nil, err
		}
	}
	body := &dict{}
	return result("Succeeded").and("inputs", content).and("outputs", body.and("body", content)), nil
}

func (r *runner) query(_, _ string, action *dict) (*dict, error) {
	inputs := mapping(action.at("inputs"))
	source, err := r.source(inputs)
	if err != nil {
		return nil, err
	}
	kept := []any{}
	for position := 0; position < len(source.items); position++ {
		item := source.items[position]
		r.evaluator.items = append(r.evaluator.items, loopItem{nil, item})
		keeps, err := r.evaluator.condition(inputs.at("where"))
		r.evaluator.items = r.evaluator.items[:len(r.evaluator.items)-1]
		if err != nil {
			return nil, err
		}
		if keeps {
			kept = append(kept, item)
		}
	}
	body := &dict{}
	return result("Succeeded").and("outputs", body.and("body", newList(kept))), nil
}

// project is a Select: each item of its source as its select says.
func (r *runner) project(_, _ string, action *dict) (*dict, error) {
	inputs := mapping(action.at("inputs"))
	source, err := r.source(inputs)
	if err != nil {
		return nil, err
	}
	projected := []any{}
	for position := 0; position < len(source.items); position++ {
		r.evaluator.items = append(r.evaluator.items, loopItem{nil, source.items[position]})
		value, err := r.evaluator.value(inputs.at("select"))
		r.evaluator.items = r.evaluator.items[:len(r.evaluator.items)-1]
		if err != nil {
			return nil, err
		}
		projected = append(projected, value)
	}
	body := &dict{}
	return result("Succeeded").and("outputs", body.and("body", newList(projected))), nil
}

func (r *runner) source(inputs *dict) (*list, error) {
	source, err := r.evaluator.value(inputs.at("from"))
	if err != nil {
		return nil, err
	}
	array, ok := source.(*list)
	if !ok {
		return nil, evaluationError("from is not an array: %s", repr(source))
	}
	return array, nil
}

func (r *runner) terminate(_, _ string, action *dict) (*dict, error) {
	inputs := action.at("inputs")
	if !truthy(inputs) {
		inputs = &dict{}
	}
	value, err := r.evaluator.value(inputs)
	if err != nil {
		return nil, err
	}
	return result("Succeeded").and("inputs", value), nil
}

// Containers --------------------------------------------------------------------------------

// held runs a container's collection, and gives its status as the container's result.
func (r *runner) held(actions any, path, name string) (*dict, error) {
	status, err := r.collection(actions, path, &name)
	if err != nil {
		return nil, err
	}
	return result(status), nil
}

func (r *runner) ifElse(name, path string, action *dict) (*dict, error) {
	met, err := r.evaluator.condition(action.at("expression"))
	if err != nil {
		return nil, err
	}
	if met {
		r.skipAll(mapping(action.at("else")).at("actions"))
		return r.held(action.at("actions"), path, name)
	}
	r.skipAll(action.at("actions"))
	return r.held(mapping(action.at("else")).at("actions"), path, name)
}

// skipAll records each action of a collection that will not run, and everything inside
// it, as Skipped, with no inputs or outputs. Azure's run history shows these actions as
// Skipped, and an expression can read them, so a failure handler that reads how every step
// ended does not stop on one. A result an action already has (from an earlier pass of a
// loop) is kept. They are not added to the steps, as they never ran.
func (r *runner) skipAll(actions any) {
	source := mapping(actions)
	for position, key := range source.keys {
		action, ok := source.values[position].(*dict)
		if !ok {
			continue
		}
		name := str(key)
		if r.evaluator.results.find(name) < 0 {
			kept := &dict{}
			kept.set("name", name)
			kept.set("status", "Skipped")
			r.evaluator.results.set(name, kept)
		}
		r.skipInside(action)
	}
}

// skipInside records everything an action that will not run holds as Skipped: the actions
// of a Scope, Foreach or Until, both branches of an If, every case and a Switch's default.
func (r *runner) skipInside(action *dict) {
	r.skipAll(action.at("actions"))
	r.skipAll(mapping(action.at("else")).at("actions"))
	r.skipAll(mapping(action.at("default")).at("actions"))
	for _, found := range mapping(action.at("cases")).values {
		if option, ok := found.(*dict); ok {
			r.skipAll(option.at("actions"))
		}
	}
}

// choose is a Switch: the first case its expression's value equals, else its default.
// Every other case, and the default when a case matched, is Skipped.
func (r *runner) choose(name, path string, action *dict) (*dict, error) {
	chosen, err := r.evaluator.value(action.at("expression"))
	if err != nil {
		return nil, err
	}
	branch := mapping(action.at("default")).at("actions")
	matched := false
	for _, found := range mapping(action.at("cases")).values {
		option, ok := found.(*dict)
		if !ok {
			continue
		}
		if !matched && equal(option.at("case"), chosen) {
			branch = option.at("actions")
			matched = true
			continue
		}
		r.skipAll(option.at("actions"))
	}
	if matched {
		r.skipAll(mapping(action.at("default")).at("actions"))
	}
	return r.held(branch, path, name)
}

func (r *runner) scope(name, path string, action *dict) (*dict, error) {
	return r.held(action.at("actions"), path, name)
}

func (r *runner) foreach(name, path string, action *dict) (*dict, error) {
	source, err := r.evaluator.value(action.at("foreach"))
	if err != nil {
		return nil, err
	}
	items, ok := source.(*list)
	if !ok {
		return nil, evaluationError("foreach is not an array: %s", repr(source))
	}
	status := "Succeeded"
	for position := 0; position < len(items.items); position++ {
		r.evaluator.items = append(r.evaluator.items, loopItem{name, items.items[position]})
		passed, err := r.collection(action.at("actions"), path, &name)
		r.evaluator.items = r.evaluator.items[:len(r.evaluator.items)-1]
		if err != nil {
			return nil, err
		}
		if passed == "Failed" {
			status = "Failed"
		}
	}
	return result(status), nil
}

func (r *runner) until(name, path string, action *dict) (*dict, error) {
	limit, err := r.evaluator.value(mapping(action.at("limit")).at("count"))
	if err != nil {
		return nil, err
	}
	count, ok := limit.(*big.Int)
	if !ok || count.Sign() < 1 {
		return nil, evaluationError("limit.count is not a positive whole number: %s", repr(limit))
	}
	status := "Succeeded"
	for pass := new(big.Int); pass.Cmp(count) < 0; pass = new(big.Int).Add(pass, big.NewInt(1)) {
		r.evaluator.iterations.set(name, pass)
		if status, err = r.collection(action.at("actions"), path, &name); err != nil {
			return nil, err
		}
		done, err := r.evaluator.condition(action.at("expression"))
		if err != nil {
			return nil, err
		}
		if done {
			break
		}
	}
	r.evaluator.iterations.remove(name)
	return result(status), nil
}

// Variables ---------------------------------------------------------------------------------

// defaultOf is the value a variable of a type starts with when it is given none.
func defaultOf(kind string) any {
	switch kind {
	case "array":
		return newList(nil)
	case "boolean":
		return false
	case "float":
		return float64(0)
	case "integer":
		return new(big.Int)
	case "object":
		return &dict{}
	case "string":
		return ""
	}
	return nil
}

func (r *runner) initialize(_, _ string, action *dict) (*dict, error) {
	for _, variable := range listed(mapping(action.at("inputs")).at("variables")) {
		entry := mapping(variable)
		value := defaultOf(util.ASCIILower(textAt(entry, "type")))
		if given, ok := entry.get("value"); ok {
			var err error
			if value, err = r.evaluator.value(given); err != nil {
				return nil, err
			}
		}
		r.evaluator.variables.set(textAt(entry, "name"), value)
	}
	return result("Succeeded"), nil
}

// write is the variable an action writes, which must be initialised, and its new value.
func (r *runner) write(action *dict) (string, any, error) {
	inputs := mapping(action.at("inputs"))
	variable := textAt(inputs, "name")
	if _, ok := r.evaluator.variables.get(variable); !ok {
		return "", nil, evaluationError("variable %s is written before it is initialised", repr(variable))
	}
	value, err := r.evaluator.value(inputs.at("value"))
	return variable, value, err
}

// wrote is the result of an action that wrote a variable.
func wrote(variable string, value any) *dict {
	inputs := &dict{}
	return result("Succeeded").and("inputs", inputs.and("name", variable).and("value", value))
}

func (r *runner) set(_, _ string, action *dict) (*dict, error) {
	variable, value, err := r.write(action)
	if err != nil {
		return nil, err
	}
	r.evaluator.variables.set(variable, value)
	return wrote(variable, value), nil
}

func (r *runner) appendToArray(_, _ string, action *dict) (*dict, error) {
	variable, value, err := r.write(action)
	if err != nil {
		return nil, err
	}
	current := r.evaluator.variables.at(variable)
	array, ok := current.(*list)
	if !ok {
		return nil, evaluationError("variable %s is not an array: %s", repr(variable), repr(current))
	}
	array.items = append(array.items, value)
	return wrote(variable, value), nil
}

func (r *runner) appendToString(_, _ string, action *dict) (*dict, error) {
	variable, value, err := r.write(action)
	if err != nil {
		return nil, err
	}
	current := r.evaluator.variables.at(variable)
	text, isText := current.(string)
	more, addsText := value.(string)
	if !isText || !addsText {
		return nil, evaluationError("appending %s to variable %s: %s", repr(value), repr(variable), repr(current))
	}
	r.evaluator.variables.set(variable, text+more)
	return wrote(variable, value), nil
}

// stepBy is an Increment or Decrement variable: the variable moved by its step, one when
// none is given, up (sign 1) or down (sign -1).
func (r *runner) stepBy(action *dict, sign int64) (*dict, error) {
	inputs := mapping(action.at("inputs"))
	variable := textAt(inputs, "name")
	if _, ok := r.evaluator.variables.get(variable); !ok {
		return nil, evaluationError("variable %s is written before it is initialised", repr(variable))
	}
	var given any = big.NewInt(1)
	if written, ok := inputs.get("value"); ok {
		given = written
	}
	step, err := r.evaluator.value(given)
	if err != nil {
		return nil, err
	}
	current := r.evaluator.variables.at(variable)
	_, _, numeric := numbers(current, step)
	if !numeric {
		return nil, evaluationError("variable %s (%s) stepped by %s", repr(variable), repr(current), repr(step))
	}
	by, err := multiply(big.NewInt(sign), step)
	if err != nil {
		return nil, err
	}
	moved, err := add(current, by)
	if err != nil {
		return nil, err
	}
	r.evaluator.variables.set(variable, moved)
	return wrote(variable, step), nil
}

// Order and outcome -------------------------------------------------------------------------

// runOrder is the collection's actions in an order that runs each after what it names,
// ties kept in declaration order.
func runOrder(members []member) ([]member, error) {
	done := []member{}
	finished := map[string]bool{}
	for len(done) < len(members) {
		ready := []member{}
		for _, found := range members {
			if !finished[found.name] && afterAll(found.action, members, finished) {
				ready = append(ready, found)
			}
		}
		if len(ready) == 0 {
			waiting := []string{}
			for _, found := range members {
				if !finished[found.name] {
					waiting = append(waiting, found.name)
				}
			}
			sort.Strings(waiting)
			return nil, evaluationError("these actions run after each other in a cycle: %s", reprNames(waiting))
		}
		for _, found := range ready {
			finished[found.name] = true
		}
		done = append(done, ready...)
	}
	return done, nil
}

// afterAll reports whether every action this one runs after, among its collection's, has
// finished.
func afterAll(action *dict, members []member, finished map[string]bool) bool {
	for _, before := range mapping(action.at("runAfter")).keys {
		name := str(before)
		if !finished[name] && isMember(members, name) != nil {
			return false
		}
	}
	return true
}

// outcome is Failed when an action Failed or TimedOut and nothing ran after it to handle
// it.
func (r *runner) outcome(members []member) string {
	for _, found := range members {
		status := r.statusOf(found.name)
		if (status == "failed" || status == "timedout") && !r.handled(found.name, status, members) {
			return "Failed"
		}
	}
	return "Succeeded"
}

func (r *runner) handled(failed, status string, members []member) bool {
	for _, found := range members {
		allowed := mapping(found.action.at("runAfter")).at(failed)
		if !r.skipped(found.name) && allows(allowed, status) {
			return true
		}
	}
	return false
}

// skipped reports whether an action was Skipped, and so did not run.
func (r *runner) skipped(name string) bool {
	found, _ := r.evaluator.results.get(name)
	return equal(mapping(found).at("status"), "Skipped")
}

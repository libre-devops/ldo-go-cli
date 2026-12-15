package logicapps

import (
	"math/big"
	"strings"

	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// Offline checks on a workflow's actions, wherever they are nested.
//
// Each was found by a real defect, and each is something the engine rejects at deploy, or
// that deploys cleanly and goes wrong when the workflow runs:
//
//   - runafter-not-sibling (error): runAfter orders siblings only. Naming an action inside
//     another container, one outside the action's own, or its own parent, is rejected
//     (InvalidTemplate, "must belong to same level"), however clean the names look.
//   - action-shape (error): a Filter array (Query), Select, Foreach, If, Switch or Until
//     missing the inputs its type needs. A Select pasted in as a Query (from and select, no
//     where) is the usual one.
//   - variable-write-in-parallel-loop (warning): a variable written inside a Foreach that
//     runs in parallel, at any depth. Variables are workflow-wide and these writes are not
//     safe under parallel passes, so a write can be lost: a check that collects rows can
//     fail open.
//   - item-outside-iteration (error): item() is bound inside a Foreach and inside a Filter
//     array's where or a Select's select; anywhere else it is null, and a toLower(item())
//     fails every run. items('X') must name a Foreach around it.
//
// A templated value (an unrendered ${...} in a .json.tftpl) is never reported: what it
// renders to cannot be known here.

// ActionProblem is something wrong with an action. Path is where, from the collection of
// actions checked (Scope, actions, Send, runAfter, Read), and Key says whether the problem
// is with the key there (an action's name, a runAfter entry) and not its value.
type ActionProblem struct {
	Severity string
	Rule     string
	Message  string
	Path     value.Path
	Key      bool
}

// needs is what each control and data action needs, as dotted paths into the action.
var needs = map[string][]string{
	"query":   {"inputs.from", "inputs.where"},
	"select":  {"inputs.from", "inputs.select"},
	"foreach": {"foreach"},
	"if":      {"expression"},
	"switch":  {"expression"},
	"until":   {"expression", "limit.count", "limit.timeout"},
}

var variableWrites = map[string]bool{
	"setvariable":            true,
	"appendtoarrayvariable":  true,
	"appendtostringvariable": true,
	"incrementvariable":      true,
	"decrementvariable":      true,
}

// notOwn are the keys holding nested actions, which are checked as actions of their own,
// and the notes an action carries, which are never evaluated.
var notOwn = map[string]bool{"actions": true, "else": true, "default": true, "cases": true, "description": true, "metadata": true}

// perItem are the inputs each data action evaluates once per item, where item() is bound.
// A Query's select is a Select pasted in as a Query: action-shape reports that, and only
// that.
var perItem = map[string][]string{"query": {"where", "select"}, "select": {"select"}}

// ActionProblems is every problem with actions (a definition's actions), in rule order.
func ActionProblems(actions yamltext.Ordered) []ActionProblem {
	nodes := ActionNodes(actions, "")
	found := []ActionProblem{}
	found = append(found, runAfterProblems(nodes)...)
	found = append(found, shapeProblems(nodes)...)
	found = append(found, parallelWriteProblems(nodes)...)
	return append(found, iterationProblems(nodes)...)
}

// textOf is an object's value at key as text: empty when it is missing or null, else as
// Python's str() writes it, so a 0 is "0" and a false "False".
func textOf(object yamltext.Ordered, key string) string {
	found := get(object, key)
	if found == nil {
		return ""
	}
	return shown(adopt(found))
}

func kindOf(action yamltext.Ordered) string { return util.ASCIILower(textOf(action, "type")) }

func templated(found any) bool {
	text, ok := found.(string)
	return ok && strings.Contains(text, TokenMark)
}

// stepsOf is keys as the steps of a path.
func stepsOf(keys []string, more ...any) value.Path {
	path := make(value.Path, 0, len(keys)+len(more))
	for _, key := range keys {
		path = append(path, key)
	}
	return append(path, more...)
}

// byName is each node by its action's name: the last, when a name is used twice.
func byName(nodes []ActionNode) map[string]ActionNode {
	found := make(map[string]ActionNode, len(nodes))
	for _, node := range nodes {
		found[node.Name] = node
	}
	return found
}

// runAfter levels ---------------------------------------------------------------------------

// runAfterProblems is each runAfter key naming the action itself, or an action at another
// level.
//
// A check that only asks whether the name is declared somewhere passes all of these. A key
// declared nowhere is not reported: that is a missing reference, not a level.
func runAfterProblems(nodes []ActionNode) []ActionProblem {
	named := byName(nodes)
	var found []ActionProblem
	for _, node := range nodes {
		for _, key := range object(get(node.Action, "runAfter")).Keys() {
			var message string
			other, declared := named[key]
			switch {
			case key == node.Name:
				message = node.Path + " runs after itself"
			case declared && !node.Siblings.Has(key):
				message = node.Path + " runs after " + other.Path + ", which is not at the same level: " +
					"runAfter can only name an action in the same collection as this one"
			default:
				continue
			}
			found = append(found, ActionProblem{"error", "runafter-not-sibling", message, stepsOf(node.Keys, "runAfter", key), true})
		}
	}
	return found
}

// Shapes ------------------------------------------------------------------------------------

// shapeProblems is control and data actions missing what their type needs.
func shapeProblems(nodes []ActionNode) []ActionProblem {
	var found []ActionProblem
	for _, node := range nodes {
		kind := kindOf(node.Action)
		var missing, said []string
		for _, key := range needs[kind] {
			if !present(node.Action, key, true) {
				missing = append(missing, key)
			}
		}
		if len(missing) > 0 {
			said = append(said, "has no "+strings.Join(missing, ", ")+", which its type needs")
		}
		if kind == "query" && present(node.Action, "inputs.select", false) {
			said = append(said, "carries inputs.select, which a Query does not take: is this meant to be a Select?")
		}
		if len(said) > 0 {
			message := node.Path + " (" + textOf(node.Action, "type") + ") " + strings.Join(said, "; it ")
			found = append(found, ActionProblem{"error", "action-shape", message, stepsOf(node.Keys), true})
		}
	}
	return found
}

// present reports whether dotted is in action; unknown when a template decides it.
func present(action yamltext.Ordered, dotted string, unknown bool) bool {
	var found any = action
	for _, key := range strings.Split(dotted, ".") {
		if templated(found) {
			return unknown
		}
		if !has(found, key) {
			return false
		}
		found = get(found, key)
	}
	return true
}

// Variable writes under a parallel Foreach ----------------------------------------------------

// parallelWriteProblems is variable writes with a parallel Foreach anywhere above them.
func parallelWriteProblems(nodes []ActionNode) []ActionProblem {
	named := byName(nodes)
	var found []ActionProblem
	for _, node := range nodes {
		if !variableWrites[kindOf(node.Action)] {
			continue
		}
		var loops []string
		for _, parent := range node.Parents {
			if outer, ok := named[parent]; ok && runsInParallel(outer.Action) {
				loops = append(loops, outer.Path)
			}
		}
		if len(loops) == 0 {
			continue
		}
		variable := textOf(object(get(node.Action, "inputs")), "name")
		if variable == "" {
			variable = "?"
		}
		where := loops[0] + ", a Foreach that runs in parallel"
		if len(loops) > 1 {
			where = strings.Join(loops, ", ") + ", Foreach loops that run in parallel"
		}
		message := node.Path + " writes variable " + util.PythonRepr(variable) + " inside " + where + ", so a write can be " +
			"lost: set runtimeConfiguration.concurrency.repetitions to 1 on every loop on " +
			"the way down"
		found = append(found, ActionProblem{"warning", "variable-write-in-parallel-loop", message, stepsOf(node.Keys), true})
	}
	return found
}

// runsInParallel reports whether an action is a Foreach running several passes at once:
// one runs 20 at a time unless set to 1, or to Sequential.
func runsInParallel(action yamltext.Ordered) bool {
	if kindOf(action) != "foreach" {
		return false
	}
	for _, option := range strings.Split(util.ASCIILower(textOf(action, "operationOptions")), ",") {
		if util.PythonStrip(option) == "sequential" {
			return false
		}
	}
	configuration := get(action, "runtimeConfiguration")
	concurrency := get(configuration, "concurrency")
	repetitions := get(concurrency, "repetitions")
	if templated(configuration) || templated(concurrency) || templated(repetitions) {
		return false
	}
	return !equal(adopt(repetitions), big.NewInt(1))
}

// item() outside an iteration ---------------------------------------------------------------

// iterationProblems is item() where nothing binds it, and items('X') with no Foreach X
// around it, each placed at the first value saying it.
func iterationProblems(nodes []ActionNode) []ActionProblem {
	named := byName(nodes)
	var found []ActionProblem
	for _, node := range nodes {
		loops := map[string]bool{}
		for _, parent := range node.Parents {
			if outer, ok := named[parent]; ok && kindOf(outer.Action) == "foreach" {
				loops[parent] = true
			}
		}
		evaluatedPerItem := perItem[kindOf(node.Action)]
		said := map[string]bool{}
		for _, own := range ownStrings(node.Action) {
			bound := len(loops) > 0 || (len(own.keys) > 1 && own.keys[0] == "inputs" && isOneOf(own.keys[1], evaluatedPerItem))
			for _, problem := range unbound(own.text, loops, bound) {
				if said[problem] {
					continue
				}
				said[problem] = true
				place := append(stepsOf(node.Keys), own.keys...)
				found = append(found, ActionProblem{"error", "item-outside-iteration", node.Path + " " + problem, place, false})
			}
		}
	}
	return found
}

// isOneOf reports whether a step of a path is one of the names.
func isOneOf(step any, names []string) bool {
	for _, name := range names {
		if step == name {
			return true
		}
	}
	return false
}

// ownString is a string among an action's own values, with the keys leading to it.
type ownString struct {
	keys value.Path
	text string
}

// ownStrings is each string among the action's own values (not its nested actions, nor
// its notes), with the keys leading to it.
func ownStrings(action yamltext.Ordered) []ownString {
	var found []ownString
	for _, pair := range action {
		if !notOwn[pair.Key] {
			found = append(found, stringsIn(pair.Value, value.Path{pair.Key})...)
		}
	}
	return found
}

func stringsIn(found any, keys value.Path) []ownString {
	switch held := found.(type) {
	case string:
		return []ownString{{keys, held}}
	case yamltext.Ordered:
		var all []ownString
		for _, pair := range held {
			all = append(all, stringsIn(pair.Value, keys.With(pair.Key))...)
		}
		return all
	case []any:
		var all []ownString
		for position, item := range held {
			all = append(all, stringsIn(item, keys.With(position))...)
		}
		return all
	}
	return nil
}

// unbound is what text's expressions say of item() and items('X') that nothing binds.
func unbound(text string, loops map[string]bool, itemBound bool) []string {
	var said []string
	for _, call := range callsOf(text) {
		name := util.ASCIILower(call.Name)
		if name == "item" && !itemBound {
			said = append(said, "uses item() outside a Foreach, a Filter array's where or a Select's "+
				"select, where it is null when the workflow runs")
			continue
		}
		if name != "items" || len(call.Arguments) == 0 {
			continue
		}
		literal, ok := call.Arguments[0].(Literal)
		if !ok {
			continue
		}
		loop, isText := literal.Value.(string)
		if (isText && loops[loop]) || templated(literal.Value) {
			continue
		}
		said = append(said, "uses items("+literalText(literal.Value)+"), but no Foreach of that name encloses it")
	}
	return said
}

// literalText is a literal of an expression as Python's repr() writes it.
func literalText(found any) string {
	if text, ok := found.(string); ok {
		return util.PythonRepr(text)
	}
	return shown(adopt(found))
}

// callsOf is every function call in the expressions text holds; one that cannot be read
// is the expression check's to report.
func callsOf(text string) []Call {
	segments, err := ExpressionSegments(text)
	if err != nil {
		return nil
	}
	var nodes []Node
	for _, segment := range segments {
		if !segment.Expression {
			continue
		}
		node, err := ParseExpression(segment.Text)
		if err != nil {
			return nil
		}
		nodes = append(nodes, node)
	}
	var calls []Call
	for _, node := range nodes {
		calls = append(calls, CallsIn(node)...)
	}
	return calls
}

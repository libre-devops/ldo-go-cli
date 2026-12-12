package logicapps

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
)

// TestWhatThePythonGives holds this package to testdata/python: what the Python ldo gives
// for each input there, written by testdata/python.py, whose head says what each line
// holds. The expression reader, every function of the evaluator, timestamps, the
// simulator, the action checks and the blanking of template tokens are each compared in
// full: results as Python writes them, and errors word for word.
func TestWhatThePythonGives(t *testing.T) {
	heldTo(t, filepath.Join("testdata", "python"))
}

// TestMoreOfWhatThePythonGives is the same over a longer run of testdata/python.py, when
// LOGICAPPS_PYTHON_CASES names the directory it wrote.
func TestMoreOfWhatThePythonGives(t *testing.T) {
	directory := os.Getenv("LOGICAPPS_PYTHON_CASES")
	if directory == "" {
		t.Skip("LOGICAPPS_PYTHON_CASES names no directory of cases")
	}
	heldTo(t, directory)
}

// mostShown is how many differences of one file are written out: the rest are counted.
const mostShown = 25

// heldTo runs every case of every file in directory, and fails for each one the Go gives
// something else for.
func heldTo(t *testing.T, directory string) {
	files, err := filepath.Glob(filepath.Join(directory, "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases in %s (%v)", directory, err)
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".jsonl"), func(t *testing.T) {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
			wrong := 0
			states := map[string]pythonCase{}
			for number, line := range lines {
				found, err := yamltext.Decode([]byte(line), true)
				if err != nil {
					t.Fatalf("line %d: %v", number+1, err)
				}
				asked := pythonCase{found.(yamltext.Ordered)}
				if asked.text("kind") == "state" {
					states[asked.text("name")] = asked.object("state")
					continue
				}
				differences := differencesOf(asked, states[asked.text("state")])
				if len(differences) == 0 {
					continue
				}
				if wrong++; wrong <= mostShown {
					t.Errorf("line %d: %s\n  %s", number+1, cut(line, 300), strings.Join(differences, "\n  "))
				}
			}
			if wrong > 0 {
				t.Errorf("%d of %d cases differ", wrong, len(lines))
			}
		})
	}
}

func cut(text string, most int) string {
	if characters := []rune(text); len(characters) > most {
		return string(characters[:most]) + "..."
	}
	return text
}

// pythonCase is one line of a file of cases.
type pythonCase struct{ yamltext.Ordered }

func (c pythonCase) at(key string) any {
	found, _ := c.Get(key)
	return found
}

func (c pythonCase) text(key string) string {
	found, _ := c.at(key).(string)
	return found
}

func (c pythonCase) object(key string) pythonCase {
	found, _ := c.at(key).(yamltext.Ordered)
	return pythonCase{found}
}

func (c pythonCase) list(key string) []any {
	found, _ := c.at(key).([]any)
	return found
}

// differencesOf is every way the Go differs from the Python for one case, evaluated
// against the state it names when it names one; panicking is one of them.
func differencesOf(asked, state pythonCase) (differences []string) {
	defer func() {
		if fault := recover(); fault != nil {
			differences = append(differences, fmt.Sprintf("panic: %v", fault))
		}
	}()
	switch kind := asked.text("kind"); kind {
	case "read":
		return readDifferences(asked)
	case "call":
		evaluator := evaluatorFor(state)
		found, err := callOf(evaluator, asked.text("name"), adopt(asked.at("args")).(*list).items)
		return oneDifference("call", wanted(asked.object("want")), gave(found, err))
	case "value", "condition":
		return valueDifferences(asked, state, kind == "condition")
	case "as_text":
		return oneDifference("as_text", asked.text("want"), AsText(asked.at("value")))
	case "timestamp_parse", "timestamp_format", "timestamp_shift", "timestamp_start":
		return timestampDifferences(asked, kind)
	case "simulate":
		return simulateDifferences(asked)
	case "actions":
		return actionDifferences(asked)
	case "tokensafe":
		return append(
			oneDifference("plain", asked.text("plain"), TokenSafeJSON(asked.text("text"))),
			oneDifference("same length", asked.text("same"), TokenSafeJSONSameLength(asked.text("text")))...)
	case "parse":
		return parseDifferences(asked)
	case "check":
		return checkDifferences(asked)
	case "compare":
		return compareDifferences(asked)
	case "defaults":
		return defaultsDifferences(asked)
	case "tables":
		return tableDifferences(asked)
	default:
		return []string{"a kind of case this test does not know: " + kind}
	}
}

// oneDifference is the difference between what the Python gave and what the Go gave,
// each written as text; a result holding half a surrogate pair is not compared.
func oneDifference(what, want, got string) []string {
	if want == got || want == surrogate {
		return nil
	}
	return []string{fmt.Sprintf("%s:\n    python %s\n    go     %s", what, cut(want, 600), cut(got, 600))}
}

// surrogate stands for a result of the Python's that a Go string cannot hold.
const surrogate = "(half a surrogate pair)"

// What each side gave, as text ------------------------------------------------------------

// wanted is what the Python gave for one thing asked of it: a value written both ways, or
// the exception it raised.
func wanted(want pythonCase) string {
	if fault := want.object("error"); fault.Ordered != nil {
		return faultWanted(fault)
	}
	if want.at("surrogate") == true {
		return surrogate
	}
	var parts []string
	for _, key := range []string{"repr", "json"} {
		if want.Has(key) {
			parts = append(parts, key+"="+want.text(key))
		} else {
			parts = append(parts, key+"_error="+faultWanted(want.object(key+"_error")))
		}
	}
	return strings.Join(parts, " | ")
}

func faultWanted(fault pythonCase) string {
	if fault.at("surrogate") == true {
		return surrogate
	}
	text := fault.text("class") + ": " + fault.text("message")
	if fault.Has("hint") {
		text += " [hint=" + fault.text("hint") + "]"
	}
	if fault.Has("action") {
		text += " [action=" + fault.text("action") + "]"
	}
	if position, ok := fault.at("position").(json.Number); ok {
		text += " [position=" + position.String() + "]"
	}
	return text
}

// gave is what the Go gave, written as wanted writes the Python's.
func gave(found any, err error) string {
	if err != nil {
		return faultGiven(err)
	}
	var parts []string
	for _, written := range []struct {
		key   string
		write func(any) (string, error)
	}{{"repr", reprOf}, {"json", dumpsOf}} {
		if text, err := written.write(found); err != nil {
			parts = append(parts, written.key+"_error="+faultGiven(err))
		} else {
			parts = append(parts, written.key+"="+text)
		}
	}
	return strings.Join(parts, " | ")
}

func reprOf(found any) (text string, err error) {
	defer rescue(&err)
	return repr(found), nil
}

func dumpsOf(found any) (text string, err error) {
	defer rescue(&err)
	return dumps(found)
}

func faultGiven(err error) string {
	switch fault := err.(type) {
	case *EvaluationError:
		text := "EvaluationError: " + fault.Error()
		if fault.Hint() != "" {
			text += " [hint=" + fault.Hint() + "]"
		}
		if fault.located {
			text += " [action=" + fault.Action + "]"
		}
		return text
	case *ExpressionError:
		text := "ExpressionError: " + fault.Error()
		if fault.Position != 0 {
			text += fmt.Sprintf(" [position=%d]", fault.Position)
		}
		return text
	case *Unhandled:
		return fault.Exception + ": " + fault.Message
	}
	return fmt.Sprintf("%T: %v", err, err)
}

// The expression reader -------------------------------------------------------------------

func readDifferences(asked pythonCase) []string {
	text := asked.text("text")
	differences := oneDifference("is an expression", fmt.Sprint(asked.at("is")), fmt.Sprint(IsExpression(text)))

	var problems []string
	for _, problem := range ExpressionProblems(text) {
		problems = append(problems, problem.Severity+" "+problem.Rule+" "+problem.Message)
	}
	var wantedProblems []string
	for _, problem := range asked.list("problems") {
		parts := problem.([]any)
		wantedProblems = append(wantedProblems, fmt.Sprintf("%s %s %s", parts...))
	}
	differences = append(differences, oneDifference("problems", strings.Join(wantedProblems, "\n"), strings.Join(problems, "\n"))...)

	segments, err := ExpressionSegments(text)
	got := ""
	if err != nil {
		got = faultGiven(err)
	} else {
		for _, segment := range segments {
			got += fmt.Sprintf("[%v %q]", segment.Expression, segment.Text)
		}
	}
	want := ""
	if fault := asked.object("segments").object("error"); fault.Ordered != nil {
		want = faultWanted(fault)
	} else {
		for _, part := range asked.object("segments").list("parts") {
			want += fmt.Sprintf("[%v %q]", part.([]any)[0], part.([]any)[1])
		}
	}
	differences = append(differences, oneDifference("segments", want, got)...)

	node, err := ParseExpression(text)
	got = ""
	if err != nil {
		got = faultGiven(err)
	} else {
		got = treeOf(node)
	}
	parse := asked.object("parse")
	want = parse.text("tree")
	if fault := parse.object("error"); fault.Ordered != nil {
		want = faultWanted(fault)
	}
	return append(differences, oneDifference("parse", want, got)...)
}

// treeOf is an expression read, written as testdata/python.py writes one.
func treeOf(node Node) string {
	switch held := node.(type) {
	case Literal:
		return "L(" + repr(adopt(held.Value)) + ")"
	case Call:
		arguments := make([]string, len(held.Arguments))
		for index, argument := range held.Arguments {
			arguments[index] = treeOf(argument)
		}
		return "C(" + held.Name + ";" + strings.Join(arguments, ",") + ")"
	case Index:
		safe := "False"
		if held.Safe {
			safe = "True"
		}
		return "I(" + treeOf(held.Base) + ";" + treeOf(held.Key) + ";" + safe + ")"
	}
	return fmt.Sprintf("%T", node)
}

// The evaluator ---------------------------------------------------------------------------

// evaluatorFor is an Evaluator over the state a case gives, as testdata/python.py makes
// the Python's.
func evaluatorFor(state pythonCase) *Evaluator {
	given := State{Trigger: state.at("trigger"), WorkflowName: state.text("workflow_name")}
	given.Parameters, _ = state.at("parameters").(yamltext.Ordered)
	given.Results, _ = state.at("results").(yamltext.Ordered)
	given.Variables, _ = state.at("variables").(yamltext.Ordered)
	for _, item := range state.list("items") {
		given.Items = append(given.Items, LoopItem{Loop: item.([]any)[0], Item: item.([]any)[1]})
	}
	given.Iterations = map[string]int{}
	for _, pair := range state.object("iterations").Ordered {
		pass, _ := pair.Value.(json.Number).Int64()
		given.Iterations[pair.Key] = int(pass)
	}
	given.Scopes = map[string][]string{}
	for _, pair := range state.object("scopes").Ordered {
		given.Scopes[pair.Key] = []string{}
		for _, member := range pair.Value.([]any) {
			given.Scopes[pair.Key] = append(given.Scopes[pair.Key], member.(string))
		}
	}
	if now := state.text("now"); now != "" {
		given.Now = momentOf(now)
	}
	return NewEvaluator(given)
}

func momentOf(text string) *time.Time {
	moment, err := ParseTimestamp(text)
	if err != nil {
		panic(err)
	}
	return &moment
}

// valueDifferences evaluates each raw value of a case in turn, by one evaluator: as a
// definition's value, or as a condition.
func valueDifferences(asked, state pythonCase, condition bool) []string {
	evaluator := evaluatorFor(state)
	var differences []string
	for index, raw := range asked.list("raws") {
		var found any
		var err error
		if condition {
			found, err = conditionOf(evaluator, adopt(raw))
		} else {
			found, err = valueOf(evaluator, adopt(raw))
		}
		want := wanted(pythonCase{asked.list("want")[index].(yamltext.Ordered)})
		differences = append(differences, oneDifference(fmt.Sprintf("raw %d", index), want, gave(found, err))...)
	}
	return differences
}

func callOf(evaluator *Evaluator, name string, arguments []any) (found any, err error) {
	defer rescue(&err)
	return evaluator.call(name, arguments)
}

func valueOf(evaluator *Evaluator, raw any) (found any, err error) {
	defer rescue(&err)
	return evaluator.value(raw)
}

func conditionOf(evaluator *Evaluator, raw any) (found any, err error) {
	defer rescue(&err)
	return evaluator.condition(raw)
}

// Timestamps ------------------------------------------------------------------------------

// isoOf is a time as Python's datetime.isoformat() writes one.
func isoOf(moment time.Time) string {
	text := moment.Format("2006-01-02T15:04:05")
	if micros := moment.Nanosecond() / 1000; micros != 0 {
		text += fmt.Sprintf(".%06d", micros)
	}
	return text + moment.Format("-07:00")
}

func timestampDifferences(asked pythonCase, kind string) []string {
	want := asked.object("want")
	wantedText := want.text("iso") + want.text("text")
	if fault := want.object("error"); fault.Ordered != nil {
		wantedText = faultWanted(fault)
	}
	var moment time.Time
	if asked.Has("moment") {
		parsed, err := time.Parse("2006-01-02T15:04:05.999999999-07:00", asked.text("moment"))
		if err != nil {
			return []string{err.Error()}
		}
		moment = parsed.UTC()
	}
	var got string
	var err error
	switch kind {
	case "timestamp_parse":
		moment, err = parseTimestamp(adopt(asked.at("value")))
		got = isoOf(moment)
	case "timestamp_format":
		got, err = formatTimestamp(moment, asked.at("layout"))
	case "timestamp_shift":
		moment, err = shift(moment, adopt(asked.at("amount")), asked.at("unit"))
		got = isoOf(moment)
	default:
		got = isoOf(StartOf(moment, asked.text("unit")))
	}
	if err != nil {
		got = faultGiven(err)
	}
	return oneDifference(kind, wantedText, got)
}

// The simulator ---------------------------------------------------------------------------

func simulateDifferences(asked pythonCase) []string {
	document, err := Parse(asked.text("text"), "<string>", asked.text("name"))
	if err != nil {
		return oneDifference("parse", faultWanted(asked.object("want").object("error")), "InputError: "+err.Error())
	}
	options := SimulateOptions{Trigger: asked.at("trigger")}
	options.Parameters, _ = asked.at("parameters").(yamltext.Ordered)
	if asked.at("mocks") != nil {
		options.Mocks = map[string][]yamltext.Ordered{}
		for _, pair := range asked.object("mocks").Ordered {
			options.Mocks[pair.Key] = []yamltext.Ordered{}
			for _, result := range pair.Value.([]any) {
				options.Mocks[pair.Key] = append(options.Mocks[pair.Key], result.(yamltext.Ordered))
			}
		}
	}
	if now := asked.text("now"); now != "" {
		options.Now = momentOf(now)
	}
	differences := oneDifference("parameter values",
		wanted(asked.object("parameter_values")), gave(adopt(ParameterValues(document)), nil))

	status, steps, err := simulate(document, options)
	want := asked.object("want")
	if fault := want.object("error"); fault.Ordered != nil || err != nil {
		got := "ran to the end: " + status
		if err != nil {
			got = faultGiven(err)
		}
		wantedText := "ran to the end: " + want.text("status")
		if fault.Ordered != nil {
			wantedText = faultWanted(fault)
		}
		return append(differences, oneDifference("run", wantedText, got)...)
	}
	differences = append(differences, oneDifference("workflow and status",
		want.text("workflow")+" "+want.text("status"), document.Name+" "+status)...)
	wantedSteps := want.list("steps")
	if len(wantedSteps) != len(steps) {
		differences = append(differences, fmt.Sprintf("steps: python %d, go %d", len(wantedSteps), len(steps)))
	}
	for index := 0; index < len(wantedSteps) && index < len(steps); index++ {
		step, parts := steps[index], wantedSteps[index].([]any)
		differences = append(differences, oneDifference(fmt.Sprintf("step %d", index),
			fmt.Sprintf("%s (%s) %s", parts[0], parts[1], parts[2]),
			fmt.Sprintf("%s (%s) %s", step.action, step.kind, step.status))...)
		differences = append(differences, oneDifference(fmt.Sprintf("step %d inputs", index),
			wanted(pythonCase{parts[3].(yamltext.Ordered)}), gave(step.inputs, nil))...)
		differences = append(differences, oneDifference(fmt.Sprintf("step %d outputs", index),
			wanted(pythonCase{parts[4].(yamltext.Ordered)}), gave(step.outputs, nil))...)
	}
	return append(differences, exportedRunDifferences(document, options, status, wantedSteps)...)
}

// exportedRunDifferences says where Simulate, which hands the steps back in core/value's
// shape, does not agree with the run just compared value by value.
//
// What it hands back is also written out, by jsontext.Dumps and by encoding/json (which
// is how a command's JSON output writes it), and each must be what Python's json.dumps
// writes: 3.0 for a float that is whole, not 3.
func exportedRunDifferences(document Document, options SimulateOptions, status string, steps []any) []string {
	simulation, err := Simulate(document, options)
	if err != nil {
		if fault, ok := err.(*Unhandled); ok && fault.Message == "Circular reference detected" {
			return nil // a list holding itself: see plain
		}
		return []string{"Simulate: " + err.Error()}
	}
	if simulation.Status != status || len(simulation.Steps) != len(steps) || simulation.Workflow != document.Name {
		return []string{fmt.Sprintf("Simulate: %s %s with %d steps", simulation.Workflow, simulation.Status, len(simulation.Steps))}
	}
	var differences []string
	for index, step := range simulation.Steps {
		parts := steps[index].([]any)
		for at, handed := range []any{step.Inputs, step.Outputs} {
			want := pythonCase{parts[3+at].(yamltext.Ordered)}
			if !want.Has("json") || want.at("surrogate") == true {
				continue
			}
			what := fmt.Sprintf("Simulate: step %d %s", index, []string{"inputs", "outputs"}[at])
			differences = append(differences, oneDifference(what, want.text("json"), jsontext.Dumps(handed, 0))...)
			if strings.Contains(want.text("json"), "NaN") || strings.Contains(want.text("json"), "Infinity") {
				continue // encoding/json has no way to write these
			}
			differences = append(differences, oneDifference(what+" by encoding/json", want.text("json"), reread(handed))...)
		}
	}
	return differences
}

// reread is a value as encoding/json writes it, read back and written as Python's
// json.dumps writes: what a command's JSON output would show of it.
func reread(handed any) string {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(handed); err != nil {
		return "encoding/json: " + err.Error()
	}
	read, err := jsontext.Loads(buffer.String())
	if err != nil {
		return "not JSON: " + err.Error()
	}
	return jsontext.Dumps(read, 0)
}

// The action checks -----------------------------------------------------------------------

func actionDifferences(asked pythonCase) []string {
	actions, _ := asked.at("actions").(yamltext.Ordered)
	if asked.Has("text") {
		document, err := Parse(asked.text("text"), "<string>", "")
		if err != nil {
			return []string{"parse: " + err.Error()}
		}
		actions = document.Actions()
	}
	var problems, wantedProblems []string
	for _, problem := range ActionProblems(actions) {
		problems = append(problems, fmt.Sprintf("%s %s %s %s %v",
			problem.Severity, problem.Rule, problem.Message, stepsText(problem.Path), problem.Key))
	}
	for _, problem := range asked.list("problems") {
		parts := problem.([]any)
		wantedProblems = append(wantedProblems, fmt.Sprintf("%s %s %s %s %v", parts[0], parts[1], parts[2], stepsText(parts[3].([]any)), parts[4]))
	}
	differences := oneDifference("problems", strings.Join(wantedProblems, "\n"), strings.Join(problems, "\n"))

	var nodes, wantedNodes []string
	for _, node := range ActionNodes(actions, "") {
		siblings := node.Siblings.Keys()
		sort.Strings(siblings)
		nodes = append(nodes, fmt.Sprintf("%q %q %q %q %q", node.Name, node.Path, node.Parents, node.Keys, siblings))
	}
	for _, node := range asked.list("nodes") {
		parts := node.([]any)
		wantedNodes = append(wantedNodes, fmt.Sprintf("%q %q %q %q %q", parts[0], parts[1], parts[2], parts[3], parts[4]))
	}
	return append(differences, oneDifference("nodes", strings.Join(wantedNodes, "\n"), strings.Join(nodes, "\n"))...)
}

// stepsText is a path with each step's type shown, so that the key "0" and the index 0
// are told apart.
func stepsText(path []any) string {
	steps := make([]string, len(path))
	for index, step := range path {
		switch held := step.(type) {
		case string:
			steps[index] = fmt.Sprintf("%q", held)
		case json.Number:
			steps[index] = held.String()
		default:
			steps[index] = fmt.Sprint(held)
		}
	}
	return "(" + strings.Join(steps, ", ") + ")"
}

package cli

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/logicapps"
)

// Running a Logic App definition offline: eval, which shows what each action produced.

var stepStatusColours = map[string]string{"Succeeded": "green", "Failed": "red", "TimedOut": "red", "Skipped": "yellow"}

// evalFlags are what eval is given beside the definition.
type evalFlags struct {
	trigger    string
	parameters string
	mocks      []string
	show       []string
	now        string
}

func logicappEval(rt *Runtime) *cobra.Command {
	common := &Common{}
	flags := &evalFlags{}
	command := &cobra.Command{
		Use:   "eval FILE",
		Short: "Run a definition offline and show what each action produced, step by step.",
		Long: "Run a definition offline and show what each action produced, step by step.\n\n" +
			"Expressions are evaluated as strictly as the engine does. Calls out (Http, ApiConnection, Workflow) need a " +
			"--mock, which can also say the call Failed, to run the failure path. Exits 3 on the first expression a real " +
			"run would fail on, naming the action.\n\n" +
			"FILE is the definition to run offline.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := flags.refused(cmd.Flags().Changed, args[0]); err != nil {
				return err
			}
			given := cmd.Flags().Changed
			return runEval(rt, pathText(args[0]), flags, given("trigger"), given("parameters"), given("now"), output)
		},
	}
	options := command.Flags()
	options.Var(namedText{&flags.trigger, "FILE"}, "trigger", "A JSON file holding the trigger body.")
	options.Var(namedText{&flags.parameters, "FILE"}, "parameters", "A JSON file of parameter values, over the definition's own.")
	options.StringArrayVar(&flags.mocks, "mock", nil, "NAME=FILE: the result action NAME gives instead of running. The file "+
		"holds a JSON object (status, outputs), or a list of them, one per run. Repeatable.")
	options.StringArrayVar(&flags.show, "show", nil, "Only this action's steps. Repeatable.")
	options.StringVar(&flags.now, "now", "", "The time utcNow() gives, ISO 8601 (2026-01-31T09:00:00Z). Without it, "+
		"utcNow() is an error, so a run gives the same output every time.")
	common.AddTable(command, "", false)
	return command
}

// refused is a usage error for a file named on the command line that is there and cannot
// be used: one that cannot be read, or a folder where --trigger or --parameters wants a
// file. The Python's Path options refuse these before the command runs, and take an empty
// name for the folder the command runs in.
func (f *evalFlags) refused(given func(string) bool, file string) error {
	for _, option := range []struct{ name, path string }{{"trigger", f.trigger}, {"parameters", f.parameters}} {
		if !given(option.name) {
			continue
		}
		if option.path == "" {
			return Usagef("--"+option.name, "file '' is a directory.")
		}
		if err := pathOption("--"+option.name, "file", option.path); err != nil {
			return err
		}
	}
	return unreadable("FILE", file)
}

// runEval runs the definition at file and writes its steps. What it is given is read in
// the Python's order, so that of two things wrong the same one is reported: the
// definition, the actions --show names, the parameters, the trigger, each mock, the time.
func runEval(rt *Runtime, file string, flags *evalFlags, hasTrigger, hasParameters, hasNow bool, output render.Output) error {
	document, err := logicapps.Load(file)
	if err != nil {
		return err
	}
	if err := knownActions(document, flags.show, file); err != nil {
		return err
	}
	options := logicapps.SimulateOptions{Parameters: yamltext.Ordered{}}
	if hasParameters {
		if options.Parameters, err = parameterValues(pathText(flags.parameters)); err != nil {
			return err
		}
	}
	if hasTrigger {
		if options.Trigger, err = jsonFile(pathText(flags.trigger)); err != nil {
			return err
		}
	}
	if options.Mocks, err = mockResults(flags.mocks); err != nil {
		return err
	}
	if hasNow {
		if options.Now, err = nowGiven(flags.now); err != nil {
			return err
		}
	}
	run, err := logicapps.Simulate(document, options)
	var fault *logicapps.EvaluationError
	if errors.As(err, &fault) {
		// A definition a real run would fail on is what eval is there to find: the error
		// is shown, and the run needs attention.
		rt.Console.Error(fault.Error(), fault.Hint())
		return Attention
	}
	if err != nil {
		return err
	}
	return writeSteps(rt, output, run, flags.show)
}

// knownActions is an error for the first of the names --show gives that no action of the
// definition has, however deep.
func knownActions(document logicapps.Document, show []string, file string) error {
	names := map[string]bool{}
	for _, node := range logicapps.ActionNodes(document.Actions(), "") {
		names[node.Name] = true
	}
	for _, name := range show {
		if !names[name] {
			return errs.Inputf("no action called %s in %s", util.PythonRepr(name), file)
		}
	}
	return nil
}

// parameterValues is the object of values a --parameters file holds.
func parameterValues(path string) (yamltext.Ordered, error) {
	found, err := jsonFile(path)
	if err != nil {
		return nil, err
	}
	values, ok := found.(yamltext.Ordered)
	if !ok {
		return nil, errs.Inputf("%s holds %s, not an object of values", path, pythonTypeName(found))
	}
	return values, nil
}

// pythonTypeName is the name of the Python type a JSON value is read as, which is what
// the Python's messages call a value of the wrong kind.
func pythonTypeName(found any) string {
	switch {
	case found == nil:
		return "NoneType"
	case value.IsWhole(found):
		return "int"
	case value.IsFloat(found):
		return "float"
	}
	switch found.(type) {
	case bool:
		return "bool"
	case string:
		return "str"
	case []any:
		return "list"
	}
	return "dict"
}

// mockResults is each --mock as its action's name and the results it gives, one per run.
// A name given twice keeps what it was last given, though each file is read.
func mockResults(items []string) (map[string][]yamltext.Ordered, error) {
	mocks := map[string][]yamltext.Ordered{}
	for _, item := range items {
		name, results, err := mockResult(item)
		if err != nil {
			return nil, err
		}
		mocks[name] = results
	}
	return mocks, nil
}

// mockResult is NAME=FILE as the action's name and its results, one per run.
func mockResult(item string) (string, []yamltext.Ordered, error) {
	name, path, found := strings.Cut(item, "=")
	if !found || name == "" || path == "" {
		return "", nil, Usagef("--mock", "--mock takes NAME=FILE, not %s", util.PythonRepr(item))
	}
	held, err := jsonFile(pathText(path))
	if err != nil {
		return "", nil, err
	}
	results, err := resultsOf(held)
	if err != nil {
		return "", nil, err
	}
	if len(results) == 0 {
		return "", nil, errs.Inputf("%s must hold a result object, or a list of them", path).
			WithHint(`a result looks like {"status": "Succeeded", "outputs": {"body": {}}}`)
	}
	return name, results, nil
}

// resultsOf is the results a mock's file holds: its one object, or each object of its
// list; none when it holds anything else. The Python looks through whatever the file
// holds for results, and a number or true cannot be looked through: it stops there with
// an error of Python's own, which is given here in Python's words.
func resultsOf(held any) ([]yamltext.Ordered, error) {
	switch found := held.(type) {
	case yamltext.Ordered:
		return []yamltext.Ordered{found}, nil
	case []any:
		results := make([]yamltext.Ordered, len(found))
		for index, item := range found {
			result, ok := item.(yamltext.Ordered)
			if !ok {
				return nil, nil
			}
			results[index] = result
		}
		return results, nil
	}
	if pythonTruthy(held) && (value.IsNumber(held) || held == true) {
		return nil, &logicapps.Unhandled{Exception: "TypeError", Message: "'" + pythonTypeName(held) + "' object is not iterable"}
	}
	return nil, nil
}

// pythonTruthy is bool(value) of a JSON value that is no object or list: false for null,
// false, zero and empty text.
func pythonTruthy(found any) bool {
	switch held := found.(type) {
	case nil:
		return false
	case bool:
		return held
	case string:
		return held != ""
	}
	if whole, ok := value.Big(found); ok {
		return whole.Sign() != 0
	}
	number, _ := value.Float(found)
	return number != 0
}

// nowGiven is the time --now gives utcNow(): a usage error when it is not a time.
func nowGiven(text string) (*time.Time, error) {
	moment, err := logicapps.ParseTimestamp(text)
	var fault *logicapps.Unhandled
	if errors.As(err, &fault) {
		return nil, err
	}
	if err != nil {
		return nil, Usagef("--now", "%s", err)
	}
	return &moment, nil
}

// jsonFile is the value the JSON file at path holds, read as the Python reads one: a byte
// order mark passed over, any line ending taken as a line feed (which is what a place in
// the text is counted in), and Python's own words for what is not JSON.
func jsonFile(path string) (any, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errs.Inputf("file not found: %s", path)
	}
	if err != nil {
		return nil, errs.Inputf("cannot read %s: %s", path, textfiles.OSFault(err, path))
	}
	text, fault := textfiles.Decode(data)
	if fault != "" {
		return nil, errs.Inputf("%s is not JSON: %s", path, fault)
	}
	found, err := jsontext.Loads(text)
	if err != nil {
		return nil, errs.Inputf("%s is not JSON: %v", path, err)
	}
	return found, nil
}

// writeSteps writes the run's steps, those of the actions show names when it names any,
// and how the run ended.
func writeSteps(rt *Runtime, output render.Output, run logicapps.Simulation, show []string) error {
	var rows [][]render.Cell
	records := []any{}
	for _, step := range run.Steps {
		if len(show) > 0 && !slices.Contains(show, stepName(step)) {
			continue
		}
		rows = append(rows, []render.Cell{render.Plain(step.Action), render.Plain(step.Type),
			render.Coloured(step.Status, stepStatusColours[step.Status]), render.Plain(stepValue(step.Inputs)),
			render.Plain(stepValue(step.Outputs))})
		records = append(records, yamltext.Ordered{{Key: "action", Value: step.Action}, {Key: "type", Value: step.Type},
			{Key: "status", Value: step.Status}, {Key: "inputs", Value: step.Inputs}, {Key: "outputs", Value: step.Outputs}})
	}
	// A step holds a definition's own values: an object's keys in its order, 3.0 not 3,
	// and NaN, which the definition may hold and JSON's own writer refuses.
	if err := emitDocuments(rt, output, []string{"ACTION", "TYPE", "STATUS", "INPUTS", "OUTPUTS"}, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d step(s): the run %s", len(run.Steps), run.Status)
	return nil
}

// stepName is the name of the action a step ran: the last part of its path.
func stepName(step logicapps.Step) string {
	return step.Action[strings.LastIndex(step.Action, "/")+1:]
}

// stepValue is a step's inputs or outputs as one cell: nothing for none, text as it is,
// and anything else as JSON on one line.
func stepValue(held any) string {
	switch found := held.(type) {
	case nil:
		return ""
	case string:
		return found
	}
	return jsontext.Dumps(held, 0)
}

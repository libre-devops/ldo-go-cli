package cli

import (
	"os"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/jsontext"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/textfiles"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/policy"
)

// Azure Policy commands: fetching aliases, and evaluating and testing definitions offline.

func azurePolicyCommand(rt *Runtime) *cobra.Command {
	group := newGroup("policy", "Azure Policy: fetch aliases, and evaluate and test definitions offline.")
	group.AddCommand(policyAliases(rt), policyEval(rt), policyTest(rt))
	return group
}

// aliasesHelp is what --aliases says.
var aliasesHelp = "A file of aliases, as " + brand.Suggest("azure policy aliases --save") + " writes. Repeatable."

// nowHelp is what --now says.
const nowHelp = "The time utcNow() gives, such as 2026-12-01T10:00:00Z. Default: now."

func policyAliases(rt *Runtime) *cobra.Command {
	common := &Common{}
	var save string
	command := &cobra.Command{
		Use:   "aliases TYPE...",
		Short: "List the aliases of resource types, the names a policy rule reads properties by, or save them to a file.",
		Long: "List the aliases of resource types, the names a policy rule reads properties by, or save them to a file.\n\n" +
			"Each alias reads the property at its path for the latest API version, as Azure does when it scans existing " +
			"resources. The file also records whether each type takes tags and a location, which decides what a rule in " +
			"Indexed mode evaluates. Saving to a file that exists replaces the types given and keeps the rest.\n\n" +
			"TYPE...: Resource types, such as Microsoft.Storage/storageAccounts, or a provider's namespace, such as " +
			"Microsoft.Storage, for all its types.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			saving := cmd.Flags().Changed("save")
			if saving {
				if err := pathOption("--save", "file", save); err != nil {
					return err
				}
			}
			catalogue, err := fetchAliases(rt, common, args)
			if err != nil {
				return err
			}
			if saving {
				return saveAliases(rt, pathText(save), catalogue)
			}
			return showAliases(rt, output, catalogue)
		},
	}
	command.Flags().Var(namedText{&save, "FILE"}, "save", "Add them to this file (made if missing), for eval and test to read "+
		"offline, instead of listing them.")
	common.AddOutput(command, true)
	return command
}

// fetchAliases is the catalogue of the types given, from the profile's Resource Manager.
func fetchAliases(rt *Runtime, common *Common, types []string) (*policy.Catalogue, error) {
	profile, err := rt.Profile(common.Profile)
	if err != nil {
		return nil, err
	}
	api, err := rt.API(profile)
	if err != nil {
		return nil, err
	}
	client, err := policy.New(api)
	if err != nil {
		return nil, err
	}
	return client.Aliases(rt.Ctx(), types)
}

// saveAliases adds catalogue to the file at path, made when it is missing.
func saveAliases(rt *Runtime, path string, catalogue *policy.Catalogue) error {
	existing := policy.NewCatalogue("")
	if _, err := os.Stat(path); err == nil {
		if existing, err = policy.ReadCatalogue(path); err != nil {
			return err
		}
	}
	if err := policy.WriteCatalogue(path, existing.Merged(catalogue)); err != nil {
		return err
	}
	count := 0
	for _, item := range catalogue.Types() {
		count += len(item.Aliases())
	}
	rt.Console.Note("saved %d resource type(s) and %d alias(es) to %s", catalogue.Len(), count, path)
	return nil
}

func showAliases(rt *Runtime, output render.Output, catalogue *policy.Catalogue) error {
	rows := [][]render.Cell{}
	records := []any{}
	for _, item := range catalogue.Types() {
		for _, alias := range item.Aliases() {
			modifiable := alias.Modifiable
			rows = append(rows, render.Cells(item.Name, alias.Name, alias.Path, render.YesNo(&modifiable)))
			records = append(records, map[string]any{"resource_type": item.Name, "alias": alias.Name, "path": alias.Path,
				"modifiable": alias.Modifiable})
		}
	}
	return rt.Console.Emit(output, []string{"TYPE", "ALIAS", "PATH", "MODIFIABLE"}, rows, records)
}

// policyEvalFlags are what eval is given beside the definition and the resources.
type policyEvalFlags struct {
	params  []string
	file    string
	aliases []string
	related string
	explain bool
	now     string
}

func policyEval(rt *Runtime) *cobra.Command {
	common := &Common{}
	flags := &policyEvalFlags{}
	command := &cobra.Command{
		Use:   "eval DEFINITION RESOURCE",
		Short: "Evaluate a policy definition against resources offline: what Azure would do to each.",
		Long: "Evaluate a policy definition against resources offline: what Azure would do to each.\n\n" +
			"The outcome is the effect Azure applies (Deny, Audit, Modify ...), compliant, or not_applicable, as Azure " +
			"decides from the mode, the rule's type, name and kind conditions, and the rule itself. A function Azure cannot " +
			"evaluate is failed, which Azure answers by denying the request.\n\n" +
			"A rule's aliases are read from --aliases files (fetch them with azure policy aliases --save), so nothing is " +
			"read from Azure.\n\n" +
			"Exits 3 when the definition would act on a resource.\n\n" +
			"DEFINITION: The definition: as the portal exports it, its properties, or its rule alone, in JSON or YAML.\n\n" +
			"RESOURCE: The resource as Resource Manager returns it, a list of them, or az's value list, in JSON or YAML; - " +
			"for stdin.",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := flags.refused(cmd.Flags().Changed, args[0]); err != nil {
				return err
			}
			return runPolicyEval(rt, flags, pathText(args[0]), args[1], cmd.Flags().Changed, output)
		},
	}
	options := command.Flags()
	options.Var(namedList{&flags.params, "NAME=VALUE"}, "param", "A parameter's value: JSON (an array, a number, true) or text. Repeatable.")
	options.Var(namedText{&flags.file, "FILE"}, "params", "Parameter values in a file: names and values, or Azure's parameter "+
		"file shape. --param wins over it.")
	options.Var(namedList{&flags.aliases, "FILE"}, "aliases", aliasesHelp)
	options.Var(namedText{&flags.related, "FILE"}, "related", "Resources an AuditIfNotExists or DeployIfNotExists effect looks for.")
	options.BoolVar(&flags.explain, "explain", false, "Show each condition, the value it compared and its result, and the "+
		"resource as Append or Modify leaves it (table and JSON).")
	options.Var(namedText{&flags.now, "TIME"}, "now", nowHelp)
	common.AddTable(command, "", false)
	return command
}

// refused is a usage error for a file named on the command line that is a folder, or that
// cannot be read, as the Python's Path options refuse them before the command runs.
func (f *policyEvalFlags) refused(given func(string) bool, definition string) error {
	if err := pathOption("DEFINITION", "file", definition); err != nil {
		return err
	}
	for _, option := range []struct{ name, path string }{{"params", f.file}, {"related", f.related}} {
		if given(option.name) {
			if err := pathOption("--"+option.name, "file", option.path); err != nil {
				return err
			}
		}
	}
	return pathOption("--aliases", "file", f.aliases...)
}

// runPolicyEval evaluates the definition against each resource, reading what it is given
// in the Python's order: the definition, the parameters, the aliases, the time, the
// related resources and the resources.
func runPolicyEval(rt *Runtime, flags *policyEvalFlags, file, resources string, given func(string) bool,
	output render.Output) error {
	definition, err := policy.LoadDefinition(file)
	if err != nil {
		return err
	}
	parameters, err := givenParameters(definition, flags, given("params"))
	if err != nil {
		return err
	}
	values, err := policy.ResolveParameters(definition, parameters)
	if err != nil {
		return err
	}
	settings := policy.Settings{Parameters: values, Explain: flags.explain, Related: []*policy.Resource{}}
	if settings.Catalogue, err = aliasCatalogue(pathTexts(flags.aliases)); err != nil {
		return err
	}
	if settings.Now, err = policyNow(rt, flags.now, given("now")); err != nil {
		return err
	}
	if given("related") {
		if settings.Related, err = policyResources(rt, pathText(flags.related)); err != nil {
			return err
		}
	}
	found, err := policyResources(rt, resources)
	if err != nil {
		return err
	}
	return showResults(rt, output, definition, found, settings)
}

func showResults(rt *Runtime, output render.Output, definition *policy.Definition, found []*policy.Resource,
	settings policy.Settings) error {
	results := make([]*policy.Result, len(found))
	rows := make([][]render.Cell, len(found))
	records := make([]any, len(found))
	acts := false
	for index, resource := range found {
		result, err := policy.Evaluate(definition, resource, settings)
		if err != nil {
			return err
		}
		results[index], rows[index], records[index] = result, resultRow(result), result.JSON()
		acts = acts || result.Acts()
	}
	if err := rt.Console.Emit(output, []string{"RESOURCE", "TYPE", "EFFECT", "OUTCOME", "REASON"}, rows, records); err != nil {
		return err
	}
	if settings.Explain && output == render.Table {
		for _, result := range results {
			explainResult(rt, result)
		}
	}
	if acts {
		return Attention
	}
	return nil
}

// givenParameters is the parameter values from --params and then each --param.
func givenParameters(definition *policy.Definition, flags *policyEvalFlags, hasFile bool) (yamltext.Ordered, error) {
	given := yamltext.Ordered{}
	if hasFile {
		path := pathText(flags.file)
		file, err := textfiles.Read(path)
		if err != nil {
			return nil, err
		}
		document, _, err := policy.ReadDocument(file.Text, path)
		if err != nil {
			return nil, err
		}
		if given, err = policy.GivenParameters(document, path); err != nil {
			return nil, err
		}
	}
	for _, pair := range flags.params {
		name, found, err := policy.ParameterArgument(pair, definition)
		if err != nil {
			return nil, err
		}
		given = given.Set(name, found)
	}
	return given, nil
}

// aliasCatalogue is the catalogue of every file of aliases given, the first naming it.
func aliasCatalogue(paths []string) (*policy.Catalogue, error) {
	source := ""
	if len(paths) > 0 {
		source = paths[0]
	}
	catalogue := policy.NewCatalogue(source)
	for _, path := range paths {
		read, err := policy.ReadCatalogue(path)
		if err != nil {
			return nil, err
		}
		catalogue = catalogue.Merged(read)
	}
	return catalogue, nil
}

// policyNow is the time --now gives, else now.
func policyNow(rt *Runtime, text string, given bool) (time.Time, error) {
	if !given {
		return rt.Clock().UTC(), nil
	}
	moment := util.ParseDatetime(text)
	if moment.IsZero() {
		return time.Time{}, errs.Inputf("--now takes a date and time, not %s", util.PythonRepr(text)).
			WithHint("such as 2026-12-01T10:00:00Z")
	}
	return moment, nil
}

// policyResources is the resources in the file source (- for stdin): one, a list of them,
// or az's {"value": [...]}.
func policyResources(rt *Runtime, source string) ([]*policy.Resource, error) {
	shown, text := source, ""
	if source == stdinSource {
		shown = "stdin"
		read, err := rt.ReadAll()
		if err != nil {
			return nil, errs.Inputf("cannot read stdin: %v", err)
		}
		text = read
	} else {
		file, err := textfiles.Read(source)
		if err != nil {
			return nil, err
		}
		text = file.Text
	}
	document, _, err := policy.ReadDocument(text, shown)
	if err != nil {
		return nil, err
	}
	if mapping, ok := document.(yamltext.Ordered); ok && !mapping.Has("type") {
		if held, _ := mapping.Get("value"); held != nil {
			if listed, isList := held.([]any); isList {
				document = listed
			}
		}
	}
	items, isList := document.([]any)
	if !isList {
		items = []any{document}
	}
	if len(items) == 0 {
		return nil, errs.Inputf("%s holds no resources", shown)
	}
	found := make([]*policy.Resource, len(items))
	for index, item := range items {
		resource, err := policy.ResourceFrom(item, shown+" resource "+strconv.Itoa(index+1))
		if err != nil {
			return nil, err
		}
		found[index] = resource
	}
	return found, nil
}

func outcomeCell(result *policy.Result) render.Cell {
	switch {
	case result.Outcome == policy.Compliant:
		return render.Coloured(result.Outcome, "green")
	case result.Acts() && (result.Outcome == "Deny" || result.Outcome == policy.Failed):
		return render.Coloured(result.Outcome, "red")
	case result.Acts():
		return render.Coloured(result.Outcome, "yellow")
	}
	return render.Plain(result.Outcome)
}

func resultRow(result *policy.Result) []render.Cell {
	resource := result.Resource
	if resource == "" {
		resource = "-"
	}
	return []render.Cell{render.Plain(resource), render.Plain(result.ResourceType), render.Plain(result.Effect),
		outcomeCell(result), render.Plain(result.Reason)}
}

// explainResult writes each condition a result's evaluation tested, and the resource as
// Append or Modify leaves it.
func explainResult(rt *Runtime, result *policy.Result) {
	heading := result.Resource
	if heading == "" {
		heading = result.ResourceType
	}
	rt.Console.Println("")
	rt.Console.Println(title(rt, heading))
	if len(result.Trace) > 0 {
		rows := make([][]render.Cell, len(result.Trace))
		for index, step := range result.Trace {
			mark := render.Coloured("false", "red")
			if step.Result {
				mark = render.Coloured("true", "green")
			}
			value := jsontext.Write(step.Value, jsontext.Options{Compact: true, ASCII: true})
			// The condition goes last, where a terminal cuts a long one to fit.
			rows[index] = []render.Cell{render.Plain(step.ShownPath()), mark, render.Plain(value), render.Plain(step.Where),
				render.Plain(step.Condition)}
		}
		rt.Console.Println(rt.Console.Table([]string{"STEP", "RESULT", "VALUE", "WHERE", "CONDITION"}, rows))
	}
	if result.ResourceAfter != nil {
		rt.Console.Println("The resource as it would be:")
		rt.Console.Println(jsontext.Dumps(result.ResourceAfter, 2))
	}
}

func policyTest(rt *Runtime) *cobra.Command {
	common := &Common{}
	var tests, only, now string
	var aliases []string
	command := &cobra.Command{
		Use:   "test [PATH]...",
		Short: "Test policy definitions offline: each case's resource in, the outcome it expects out.",
		Long: "Test policy definitions offline: each case's resource in, the outcome it expects out.\n\n" +
			"Each definition's test file (a YAML file of its name under the tests folder) lists cases, each a resource as " +
			"Resource Manager returns it, any parameter values, related resources and the outcome expected: an effect, " +
			"compliant, not_applicable or failed. A definition with no tests, and anything wrong in a test file (with its " +
			"line and column), fail too.\n\n" +
			"Exits 3 when a case fails.\n\n" +
			"[PATH]...: Definition files, or folders of them, searched to any depth. Default: definitions.",
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := pathOption("--tests", "dir", tests); err != nil {
				return err
			}
			if err := pathOption("--aliases", "file", aliases...); err != nil {
				return err
			}
			if err := unreadable("[PATH]...", args...); err != nil {
				return err
			}
			return runPolicyTests(rt, pathsOr(pathTexts(args), "definitions"), pathText(tests), only, pathTexts(aliases),
				now, cmd.Flags().Changed("now"), output)
		},
	}
	options := command.Flags()
	tests = "tests"
	options.Var(namedText{&tests, "FOLDER"}, "tests", "The folder of test files.")
	options.StringVar(&only, "case", "", "Only the cases of this name.")
	options.Var(namedList{&aliases, "FILE"}, "aliases", aliasesHelp+" Default: aliases.json in the tests folder, when it is there.")
	options.Var(namedText{&now, "TIME"}, "now", nowHelp)
	common.AddTable(command, "", false)
	return command
}

// runPolicyTests tests the definitions in paths against their tests in the folder tests,
// and shows how each case went: Attention when one failed.
func runPolicyTests(rt *Runtime, paths []string, tests, only string, aliases []string, now string, hasNow bool,
	output render.Output) error {
	found, err := policy.FindDefinitions(paths)
	if err != nil {
		return err
	}
	suite, err := policy.LoadSuite(found, tests)
	if err != nil {
		return err
	}
	if fallback := pathInside(tests, "aliases.json"); len(aliases) == 0 && isRegularFile(fallback) {
		aliases = []string{fallback}
	}
	catalogue, err := aliasCatalogue(aliases)
	if err != nil {
		return err
	}
	moment, err := policyNow(rt, now, hasNow)
	if err != nil {
		return err
	}
	results := policy.RunSuite(suite, catalogue, moment, only)
	rows := make([][]render.Cell, len(results))
	records := make([]any, len(results))
	failed := 0
	for index, result := range results {
		rows[index], records[index] = policyCaseRow(result), policyCaseRecord(result)
		if !result.Passed {
			failed++
		}
	}
	if err := rt.Console.Emit(output, []string{"DEFINITION", "CASE", "EXPECT", "OUTCOME", "RESULT", "DETAIL"}, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d definition(s): %d passed, %d failed", len(suite), len(results)-failed, failed)
	if failed > 0 {
		return Attention
	}
	return nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func policyCaseRow(result policy.CaseResult) []render.Cell {
	mark := render.Coloured("fail", "red")
	if result.Passed {
		mark = render.Coloured("pass", "green")
	}
	return []render.Cell{render.Plain(result.Definition), render.Plain(dash(result.Case)),
		render.Plain(dash(result.Expected)), render.Plain(dash(result.Outcome)), mark, render.Plain(result.Detail)}
}

func policyCaseRecord(result policy.CaseResult) map[string]any {
	trace := []any{}
	if result.Result != nil && !result.Passed {
		trace = policy.StepsJSON(result.Result.Trace)
	}
	return map[string]any{
		"definition": result.Definition, "case": orNil(result.Case), "expect": orNil(result.Expected),
		"outcome": orNil(result.Outcome), "passed": result.Passed, "detail": orNil(result.Detail),
		"where": orNil(result.Where), "trace": trace,
	}
}

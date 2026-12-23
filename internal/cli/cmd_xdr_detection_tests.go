package cli

import (
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

// xdr detections test: run custom detection rules against test rows in the Kusto emulator.
//
// The rules are YAML files for terraform-msgraph-xdr-custom-detection-rules; each has a
// test file of the same name under the tests folder. Nothing here signs in or reaches a
// tenant: the only engine is a Kusto emulator on this machine. xdr hunts test
// (cmd_xdr_hunts.go) runs hunting queries the same way, through runSuite, and copilot test
// (cmd_copilot_kql.go) shows how its cases went the same way.

// namedList is a repeatable option whose help names what it takes (--exclusions PATH, not
// --exclusions stringArray), as the Python's help does.
type namedList struct {
	values *[]string
	name   string
}

// String is empty, so the help shows no default.
func (n namedList) String() string { return "" }

func (n namedList) Set(text string) error {
	*n.values = append(*n.values, text)
	return nil
}

func (n namedList) Type() string { return n.name }

// suiteOptions is what detections test, hunts test and copilot test take alike: the tests folder, tables
// of one's own, the cases to run and the emulator's address.
type suiteOptions struct {
	tests  string
	tables []string
	cases  []string
	engine string
}

// add gives cmd --tests, --tables, --case and --engine.
func (s *suiteOptions) add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&s.tests, "tests", "tests", "The folder of test files: each one's is the file of its name, at any depth.")
	flags.StringArrayVar(&s.tables, "tables", nil, "Tables of your own, or replacing one of Defender's: a JSON file such as "+
		`{"tables": {"MyTable": {"Timestamp": "datetime"}}}. Repeatable.`)
	flags.StringArrayVar(&s.cases, "case", nil, "Only the cases of this name. Repeatable.")
	flags.StringVar(&s.engine, "engine", "", "The Kusto emulator's address. It must be on this machine. Default: $"+
		brand.EnvVar("KUSTO_ENGINE")+", else "+detections.DefaultEngine+".")
}

// check is a usage error for a tests folder that is a file, or a tables file that is a
// folder, or either that cannot be read.
func (s *suiteOptions) check() error {
	if err := pathOption("--tests", "dir", s.tests); err != nil {
		return err
	}
	return pathOption("--tables", "file", s.tables...)
}

// extraTables is the tables in every --tables file, a later one's replacing an earlier's.
func (s *suiteOptions) extraTables() (detections.Tables, error) {
	extra := detections.Tables{}
	for _, path := range s.tables {
		read, err := detections.ReadTables(path)
		if err != nil {
			return nil, err
		}
		extra = extra.With(read)
	}
	return extra, nil
}

// address is the emulator's address: --engine, else the environment's, else where the
// emulator answers when it is started as the help says.
func (s *suiteOptions) address(rt *Runtime, cmd *cobra.Command) string {
	if cmd.Flags().Changed("engine") {
		return s.engine
	}
	if named := rt.Env(brand.EnvVar("KUSTO_ENGINE")); named != "" {
		return named
	}
	return detections.DefaultEngine
}

// emulatorHelp is how to start the emulator, as each test command's help says it.
const emulatorHelp = "The emulator is Microsoft's Kusto engine in a container. Starting it accepts Microsoft's licence for it: " +
	"docker run -d -e ACCEPT_EULA=Y -p 8080:8080 " + detections.EmulatorImage + " (or podman run)."

func detectionsTest(rt *Runtime) *cobra.Command {
	common := &Common{}
	options := &suiteOptions{}
	var exclusions []string
	command := &cobra.Command{
		Use:   "test [PATH]...",
		Short: "Test custom detection rules in the Kusto emulator: each case's rows in, its alert out.",
		Long: "Test custom detection rules in the Kusto emulator: each case's rows in, its alert out.\n\n" +
			"Each rule's test file lists cases, each with rows for Defender's tables and whether the rule should alert on " +
			"them. A case runs alone: its rows are loaded into a scratch database, the rule's query runs, and the case " +
			"passes when it alerts (or not) as expected and its result has the columns Defender needs and the rule maps. A " +
			"rule with no tests, and anything wrong in a test file (with its line and column), fail too.\n\n" +
			"Each rule's query runs once on empty tables before its cases. A query the engine refuses is one failure for " +
			"its rule, at its line and column in the rule's file (with the column or table meant, for a misspelt one), and " +
			"its cases do not run.\n\n" +
			"With --exclusions, each rule runs as the Terraform module deploys it: with a where appended leaving out what " +
			"the exclusions in force today say, so a case shows whether an exclusion hides an alert it should not. One past " +
			"its date is not applied. An exclusion file that cannot be read stops the run; xdr detections check " +
			"--exclusions says what else is wrong with them.\n\n" +
			emulatorHelp + "\n\n" +
			"Exits 3 when a case fails, and 1 when the emulator cannot be reached.\n\n" +
			"[PATH]...: Rule files, or folders of them, searched to any depth. Default: rules.",
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := suitePaths(options, args, exclusions); err != nil {
				return err
			}
			writePlainly(rt)
			excluded, err := exclusionsToApply(exclusions)
			if err != nil {
				return err
			}
			return runSuite(rt, detections.DetectionTests, pathsOr(args, "rules"), options, options.address(rt, cmd), output, excluded)
		},
	}
	options.add(command)
	command.Flags().Var(namedList{&exclusions, "PATH"}, "exclusions", "Exclusion files, or folders of them: each rule runs with "+
		"those in force applied, as it is deployed. Repeatable.")
	common.AddTable(command, "", false)
	return command
}

// suitePaths is a usage error for a path a test command was given that it cannot take:
// its rules or hunts, its options' files and folders, and its exclusions.
func suitePaths(options *suiteOptions, paths, exclusions []string) error {
	if err := pathOption("[PATH]...", "path", paths...); err != nil {
		return err
	}
	if err := options.check(); err != nil {
		return err
	}
	return pathOption("--exclusions", "path", exclusions...)
}

// pathsOr is paths, or the one folder otherwise when none was given.
func pathsOr(paths []string, otherwise string) []string {
	if len(paths) == 0 {
		return []string{otherwise}
	}
	return paths
}

// exclusionsToApply is the exclusions in the files paths name: an Input error at the
// first problem.
func exclusionsToApply(paths []string) ([]detections.Exclusion, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	files, err := detections.FindRules(paths, "exclusion files")
	if err != nil {
		return nil, err
	}
	loaded := detections.ReadExclusions(files)
	if problems := loaded.Errors(); len(problems) > 0 {
		first := problems[0]
		return nil, errs.Inputf("%s:%d:%d: %s", first.Path, first.Note.Line, first.Note.Column, first.Note.Message).
			WithHint("run %s to see every problem", brand.Suggest("xdr detections check --exclusions"))
	}
	return loaded.Exclusions, nil
}

// runSuite runs the tests of the files paths names, rules or hunts as kind says, in the
// emulator at engine, each rule with the exclusions excluded in force applied, and shows
// how each case went: Attention when one failed.
func runSuite(rt *Runtime, kind detections.TestKind, paths []string, options *suiteOptions, engine string,
	output render.Output, excluded []detections.Exclusion) error {
	extra, err := options.extraTables()
	if err != nil {
		return err
	}
	known := detections.DefenderTables().With(extra)
	found, err := detections.FindRules(paths, "")
	if err != nil {
		return err
	}
	if len(found) == 0 {
		return errs.Inputf("there are no %s files to test", kind.Noun).WithHint("name %s files or a folder", kind.Noun)
	}
	// The day is UTC's, as the Python's is: an exclusion is in force to the end of its date
	// there, whatever this machine's zone.
	now := rt.Clock().UTC()
	suite, err := detections.LoadTests(found, options.tests, known, detections.LoadOptions{
		Cases: options.cases, Kind: kind, Excluded: excluded, Today: now})
	if err != nil {
		return err
	}
	if len(excluded) > 0 {
		tuned := 0
		for _, rule := range suite {
			if rule.Excluded != "" {
				tuned++
			}
		}
		rt.Console.Note("%d exclusion(s) in force, applied to %d rule(s)", len(detections.ActiveExclusions(excluded, now)), tuned)
	}
	results, err := runInEmulator(rt, engine, suite, known, now)
	if err != nil {
		return err
	}
	return showSuite(rt, kind, len(suite), results, output)
}

// showSuite shows how each case of the files under test, of which there are tested, went:
// Attention when one failed.
func showSuite(rt *Runtime, kind detections.TestKind, tested int, results []detections.CaseResult, output render.Output) error {
	rows := make([][]render.Cell, len(results))
	records := make([]any, len(results))
	failed := 0
	for index, result := range results {
		rows[index], records[index] = caseRow(result), caseRecord(kind, result)
		if !result.Passed {
			failed++
		}
	}
	headers := []string{strings.ToUpper(kind.Noun), "CASE", "EXPECT", "ROWS", "RESULT", "DETAIL"}
	if err := rt.Console.Emit(output, headers, rows, records); err != nil {
		return err
	}
	rt.Console.Note("%d %s: %d passed, %d failed", tested, kind.Nouns(), len(results)-failed, failed)
	if failed > 0 {
		return Attention
	}
	return nil
}

// runInEmulator runs every case of suite in the emulator at engine, in a run that started
// at now, and is how each went. An emulator that stops answering part way ends the run with
// its error, and nothing shown.
func runInEmulator(rt *Runtime, engine string, suite []detections.RuleTests, known detections.Tables,
	now time.Time) ([]detections.CaseResult, error) {
	emulator, err := openEmulator(rt, engine)
	if err != nil {
		return nil, err
	}
	return detections.RunTests(rt.Ctx(), emulator, suite, known, now)
}

// openEmulator is the emulator at engine, which has answered.
func openEmulator(rt *Runtime, engine string) (*detections.KustoEmulator, error) {
	// An address that is not this machine's is refused before anything else is, so it is
	// asked first, whatever the network settings say.
	client, clientErr := rt.HTTP()
	emulator, err := detections.NewKustoEmulator(engine, client)
	if err != nil {
		return nil, err
	}
	if clientErr != nil {
		return nil, clientErr
	}
	if _, err := emulator.Version(rt.Ctx()); err != nil {
		return nil, err
	}
	return emulator, nil
}

// caseRow is how a case went, as a row of the table.
func caseRow(result detections.CaseResult) []render.Cell {
	expect := strings.ReplaceAll(result.Expect, "_", " ")
	if result.Count != "" {
		expect += " (" + string(result.Count) + ")"
	}
	rows := "-"
	if result.Ran {
		rows = strconv.Itoa(result.Rows)
	}
	verdict := render.Coloured("fail", "red")
	if result.Passed {
		verdict = render.Coloured("pass", "green")
	}
	return []render.Cell{render.Plain(result.Rule), render.Plain(or(result.Case, "-")), render.Plain(or(expect, "-")),
		render.Plain(rows), verdict, render.Plain(result.Detail)}
}

// caseRecord is how a case went, as a record: named for its rule or its hunt, with null
// for what a problem row has none of.
func caseRecord(kind detections.TestKind, result detections.CaseResult) map[string]any {
	record := map[string]any{kind.Noun: result.Rule, "case": orNil(result.Case), "expect": orNil(result.Expect),
		"count": nil, "rows": nil, "passed": result.Passed, "detail": orNil(result.Detail)}
	if result.Count != "" {
		record["count"] = result.Count
	}
	if result.Ran {
		record["rows"] = result.Rows
	}
	return record
}

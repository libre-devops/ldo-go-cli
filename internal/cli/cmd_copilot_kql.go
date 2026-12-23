package cli

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/copilot"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

// copilot test: run the KQL in Copilot agents (.kql files, and Security Copilot manifests'
// KQL skills) against test rows in the Kusto emulator. Nothing here signs in or reaches a
// tenant: the only engine is a Kusto emulator on this machine.

func copilotTest(rt *Runtime) *cobra.Command {
	common := &Common{}
	options := &suiteOptions{}
	var target string
	command := &cobra.Command{
		Use:   "test PATH...",
		Short: "Test Copilot agents' KQL in the Kusto emulator: each case's rows in, its result out.",
		Long: "Test Copilot agents' KQL in the Kusto emulator: each case's rows in, its result out.\n\n" +
			"Each query's tests are the file of its name under the tests folder: a .kql file's stem, or a KQL skill's Name. A " +
			"case gives the rows for the tables the query reads, values for its placeholders in inputs (a skill's " +
			"DefaultValue fills one a case leaves out), and what to expect: rows or no_rows, optionally how many (count), the " +
			"columns the result must have, and output, rows the result must hold, each matched on the columns it gives. A " +
			"case runs alone, on its own rows, in a scratch database.\n\n" +
			"A query runs on the tables of the product it targets: a skill's Target, or for a .kql file --target, its name or " +
			"the tables it names. Defender's advanced hunting tables and a Sentinel workspace's (with Defender's as its " +
			"connector writes them there) are built in; --tables adds your own. A placeholder that is not an input, such as " +
			"dataset:X, means the query is not rendered yet, and is a failure.\n\n" +
			emulatorHelp + "\n\n" +
			"Exits 3 when a case fails, and 1 when the emulator cannot be reached.\n\n" +
			"PATH...: .kql files, Security Copilot manifests, or folders of them, searched to any depth.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := unreadable("PATH...", args...); err != nil {
				return err
			}
			if err := options.check(); err != nil {
				return err
			}
			writePlainly(rt)
			return runQueries(rt, args, target, options, options.address(rt, cmd), output)
		},
	}
	options.add(command)
	command.Flags().Lookup("tables").Usage = "Tables of your own, or replacing a built-in one: a JSON file such as " +
		`{"MyTable": [{"name": "TimeGenerated", "type": "datetime"}]}, or {"tables": {"MyTable": {"TimeGenerated": "datetime"}}}. ` +
		"Repeatable."
	command.Flags().StringVar(&target, "target", copilot.AutoTables, "The tables a .kql file runs on: defender, sentinel (a "+
		"workspace's), or none (only --tables). auto decides by the file's name (alerts.sentinel.kql), then the tables it names. "+
		"A skill runs on its Target's.")
	common.AddTable(command, "", false)
	return command
}

// runQueries runs the tests of the queries paths name in the emulator at engine, each on
// the tables of its product, and shows how each case went.
func runQueries(rt *Runtime, paths []string, target string, options *suiteOptions, engine string, output render.Output) error {
	if !slices.Contains(copilot.TableTargets, target) {
		return errs.Inputf("--target %s is not one of %s", target, strings.Join(copilot.TableTargets, ", ")).
			WithHint("give defender, sentinel, none, or auto")
	}
	extra, err := options.extraTables()
	if err != nil {
		return err
	}
	queries, err := copilot.FindQueries(paths, target)
	if err != nil {
		return err
	}
	if len(queries) == 0 {
		return errs.Inputf("there are no queries to test").WithHint("name .kql files or manifests")
	}
	groups, err := copilot.LoadQueryTests(queries, options.tests, extra, options.cases)
	if err != nil {
		return err
	}
	now := rt.Clock().UTC()
	emulator, err := openEmulator(rt, engine)
	if err != nil {
		return err
	}
	results := []detections.CaseResult{}
	for _, group := range groups {
		found, err := detections.RunTests(rt.Ctx(), emulator, group.Suite, group.Known, now)
		if err != nil {
			return err
		}
		results = append(results, found...)
	}
	return showSuite(rt, copilot.QueryTests, len(queries), results, output)
}

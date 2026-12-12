package cli

import (
	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/microsoft/detections"
)

// xdr hunts test: run hunting queries kept as files against test rows in the Kusto
// emulator.
//
// A hunt is a YAML file whose query holds its KQL, and whatever else a team keeps with it
// (the question it answers, what to do with its rows). Its tests are a file of the same
// name under the tests folder, read and run as a detection rule's are
// (cmd_xdr_detection_tests.go), but a case expects rows or none, and the result need not
// have the columns an alert needs. Nothing here signs in or reaches a tenant: the only
// engine is a Kusto emulator on this machine.

// huntsCommand is xdr hunts: test.
func huntsCommand(rt *Runtime) *cobra.Command {
	group := newGroup("hunts", "Hunting queries kept as YAML files: test them offline in the Kusto emulator.")
	group.AddCommand(huntsTest(rt))
	return group
}

func huntsTest(rt *Runtime) *cobra.Command {
	common := &Common{}
	options := &suiteOptions{}
	command := &cobra.Command{
		Use:   "test [PATH]...",
		Short: "Test hunting queries in the Kusto emulator: each case's rows in, the hunt's rows out.",
		Long: "Test hunting queries in the Kusto emulator: each case's rows in, the hunt's rows out.\n\n" +
			"A hunt is a YAML file whose query key holds its KQL; anything else in it is yours. Each hunt's test file, of the " +
			"same name under the tests folder, lists cases, each with rows for Defender's tables and what the hunt should " +
			"return on them: expect rows or no_rows, with count for exactly how many, and columns for those the result must " +
			"have. A case runs alone: its rows are loaded into a scratch database, the hunt's query runs, and the case " +
			"passes when it returns what the case says.\n\n" +
			"A hunt may summarise, so unlike a detection rule its result need not have the columns Defender needs to raise " +
			"an alert. Everything else is as detections test does it: a hunt with no tests, anything wrong in a test file " +
			"and a query the engine refuses fail, each at its line and column.\n\n" +
			"To run a hunt in the tenant, pipe its query, from yaml get FILE query, to xdr hunt.\n\n" +
			"Exits 3 when a case fails, and 1 when the emulator cannot be reached.\n\n" +
			"[PATH]...: Hunt files, or folders of them, searched to any depth. Default: hunts.",
		RunE: func(cmd *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			if err := suitePaths(options, args, nil); err != nil {
				return err
			}
			writePlainly(rt)
			return runSuite(rt, detections.HuntTests, pathsOr(args, "hunts"), options, options.address(rt, cmd), output, nil)
		},
	}
	options.add(command)
	common.AddTable(command, "", false)
	return command
}

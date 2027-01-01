package cli

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
	"github.com/libre-devops/ldo-go-cli/internal/terraform/coverage"
)

// terraform coverage: a module's resources held against the schema of their providers, for
// the arguments and blocks the module does not expose.

func terraformCoverageCommand(rt *Runtime) *cobra.Command {
	var common Common
	var schemaFile string
	command := &cobra.Command{
		Use:   "coverage [FOLDER]...",
		Short: "Check that a module exposes every argument and block of the resources it manages.",
		Long: "Check that a module exposes every argument and block of the resources it manages.\n\n" +
			"Each resource in a folder's own .tf files is held against the schema of its provider. An argument or a nested " +
			"block the module never sets is missing, and so is a timeouts block the resource could have. A deprecated " +
			"argument it still sets, and one the provider does not have, are found too; a deprecated one it leaves out is " +
			"as it should be.\n\n" +
			"A gap left on purpose goes in the folder's .schema-coverage.yaml, under exclusions, with a path (the resource " +
			"type, then the argument or block, with nested blocks separated by dots) and a reason. An entry that is no gap " +
			"any more is found as well.\n\n" +
			"Without --schema, terraform (or OpenTofu's tofu) must be on PATH and each folder initialised already: nothing " +
			"here runs terraform init. With it, no tool is needed, and the versions of the providers are not known. The " +
			"files are only read.\n\n" +
			"Exits 3 when it finds anything, so a pipeline can gate on it.",
		RunE: func(_ *cobra.Command, args []string) error {
			output, err := common.Output(rt)
			if err != nil {
				return err
			}
			folders := args
			if len(folders) == 0 {
				folders = []string{"."}
			}
			reports, err := coverageReports(rt, folders, schemaFile)
			if err != nil {
				return err
			}
			return showCoverage(rt, output, reports)
		},
	}
	command.Flags().StringVar(&schemaFile, "schema", "", "The provider schema, as terraform providers schema -json writes it, "+
		"for every folder. Default: terraform, or tofu, is asked in each folder.")
	common.AddOutput(command, true)
	command.Flags().Lookup("profile").Hidden = true
	return command
}

// coverageReports is each folder held against the schema in schemaFile, or against the one
// terraform gives for it when no file is named.
func coverageReports(rt *Runtime, folders []string, schemaFile string) ([]*coverage.Report, error) {
	var given *coverage.Schema
	var tool *process.Command
	var err error
	if schemaFile != "" {
		given, err = coverage.LoadSchema(filepath.Clean(schemaFile))
	} else {
		tool, err = terraform.RequireFormatter(rt.lookPath(), rt.runner())
	}
	if err != nil {
		return nil, err
	}
	reports := make([]*coverage.Report, 0, len(folders))
	for _, folder := range folders {
		folder = filepath.Clean(folder)
		held := given
		if tool != nil {
			if held, err = coverage.DumpSchema(rt.Ctx(), tool, folder); err != nil {
				return nil, err
			}
		}
		report, err := coverage.Check(folder, held)
		if err != nil {
			return nil, err
		}
		reports = append(reports, report)
	}
	return reports, nil
}

func showCoverage(rt *Runtime, output render.Output, reports []*coverage.Report) error {
	var rows [][]render.Cell
	records := []any{}
	for _, report := range reports {
		for _, problem := range report.Problems {
			rows = append(rows, []render.Cell{render.Plain(coveragePlace(problem)), render.Plain(coverageResource(problem)),
				render.Coloured(problem.Kind, "yellow"), render.Plain(problem.Path), render.Plain(problem.Message)})
			records = append(records, map[string]any{
				"module": report.Folder, "file": problem.File, "line": orNilInt(problem.Line),
				"resource": orNil(problem.Resource), "kind": problem.Kind, "path": problem.Path,
				"provider": orNil(problem.Provider), "provider_version": orNil(report.VersionOf(problem.Provider)),
				"message": problem.Message,
			})
		}
	}
	if err := rt.Console.Emit(output, []string{"FILE", "RESOURCE", "KIND", "PATH", "WHAT TO DO"}, rows, records); err != nil {
		return err
	}
	for _, report := range reports {
		coverageNotes(rt, report, len(reports) > 1)
	}
	if len(records) > 0 {
		return Attention
	}
	return nil
}

// coverageResource is the resource a problem is in: a dash for an entry of the exclusions
// file, which names none.
func coverageResource(problem coverage.Problem) string {
	if problem.Resource == "" {
		return "-"
	}
	return problem.Resource
}

// coveragePlace is where a problem is: the file, with :line after it when there is one.
func coveragePlace(problem coverage.Problem) string {
	if problem.Line == 0 {
		return problem.File
	}
	return fmt.Sprintf("%s:%d", problem.File, problem.Line)
}

// coverageNotes says what could not be checked, which providers the module was held against,
// and the check in one line: each with the folder before it when there are several.
func coverageNotes(rt *Runtime, report *coverage.Report, several bool) {
	before := ""
	if several {
		before = report.Folder + ": "
	}
	for _, warning := range report.Warnings {
		rt.Console.Warn("%s%s", before, warning)
	}
	if len(report.Providers) > 0 {
		held := make([]string, len(report.Providers))
		for index, provider := range report.Providers {
			version := provider.Version
			if version == "" {
				version = "(version not known)"
			}
			held[index] = provider.Address + " " + version
		}
		rt.Console.Note("%sheld against %s", before, strings.Join(held, ", "))
	}
	rt.Console.Note("%s%s", before, report.Summary())
}

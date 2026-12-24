package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
	tfpolicy "github.com/libre-devops/ldo-go-cli/internal/terraform/policy"
)

// Terraform policy commands: policies and their tests, checked offline. Their layout, what the
// Libre DevOps standard asks for, tfpolicy's own validation and tests, and whether a test would
// notice each policy going wrong.

func terraformPolicyCommand(rt *Runtime) *cobra.Command {
	group := newGroup("policy", "Terraform policies (files ending .policy.hcl) and their tests, checked offline: their layout, "+
		"the Libre DevOps standard, tfpolicy's own checks, and whether a test would notice each policy going wrong.")
	group.AddCommand(tfPolicyCheck(rt), tfPolicyLint(rt), tfPolicyValidate(rt), tfPolicyTest(rt), tfPolicyFmt(rt))
	return group
}

// tfPolicyStages are the stages of a Terraform run that tfpolicy judges policies at.
var tfPolicyStages = []string{"plan", "setup"}

// tfPolicyFlags are what the commands are given beside the folder. Each has the options that
// mean something to it.
type tfPolicyFlags struct {
	common        Common
	tests         string
	stage         string
	exclude       []string
	allowUntested bool
	inputs        []string
	inputFile     string
}

// tfPolicyWork is what a command does with the policies it finds.
type tfPolicyWork func(output render.Output, tree *tfpolicy.Tree, settings tfpolicy.Settings) error

// command is a command that does work once its options make sense and the policies are found.
func (f *tfPolicyFlags) command(rt *Runtime, name, short, more string, work tfPolicyWork) *cobra.Command {
	command := &cobra.Command{
		Use: name + " [FOLDER]", Short: short,
		Long: short + "\n\n" + more + "\n\n[FOLDER]: The folder of the policies (files ending .policy.hcl). The folders " +
			"beneath it are included, apart from hidden and linked ones. Default: " + tfpolicy.Policies + ".",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			writePlainly(rt)
			output, err := f.common.Output(rt)
			if err != nil {
				return err
			}
			folder := tfpolicy.Policies
			if len(args) > 0 {
				folder = pathText(args[0])
			}
			if err := f.refused(cmd.Flags().Changed, folder); err != nil {
				return err
			}
			path := func(option, value string) string { // nothing, when the option is not given
				if !cmd.Flags().Changed(option) {
					return ""
				}
				return pathText(value)
			}
			settings, err := tfpolicy.NewSettings(f.stage, f.inputs, path("input-file", f.inputFile))
			if err != nil {
				return err
			}
			tree, err := tfpolicy.Find(folder, path("tests", f.tests))
			if err != nil {
				return err
			}
			return work(output, tree, settings)
		},
	}
	f.common.AddTable(command, "", false)
	return command
}

// refused is a usage error for an option whose value cannot be one, and for a folder or a file
// that is there and cannot be read.
func (f *tfPolicyFlags) refused(given func(string) bool, folder string) error {
	if err := unreadable("[FOLDER]", folder); err != nil {
		return err
	}
	for _, option := range []struct{ name, path string }{{"tests", f.tests}, {"input-file", f.inputFile}} {
		if given(option.name) {
			if err := unreadable("--"+option.name, pathText(option.path)); err != nil {
				return err
			}
		}
	}
	if given("stage") && !slices.Contains(tfPolicyStages, f.stage) {
		return Usagef("--stage", "%s is not one of '%s'", util.PythonRepr(f.stage), strings.Join(tfPolicyStages, "', '"))
	}
	if err := tfpolicy.RequireRules(f.exclude); err != nil {
		return Usagef("--exclude", "%s", err)
	}
	for _, pair := range f.inputs {
		if name, _, is := strings.Cut(pair, "="); !is || util.PythonStrip(name) == "" {
			return Usagef("--input", "give NAME=VALUE, not %s", util.PythonRepr(pair))
		}
	}
	return nil
}

// Each of these adds options to a command.

func (f *tfPolicyFlags) addTests(command *cobra.Command) {
	command.Flags().Var(namedText{&f.tests, "FOLDER"}, "tests", "The folder of their tests (files ending .policytest.hcl), laid "+
		"out as the policies are. Default: tests beside the policies' folder when it holds any, else the policies' own folder.")
}

func (f *tfPolicyFlags) addStage(command *cobra.Command) {
	f.stage = tfPolicyStages[0]
	command.Flags().Var(namedText{&f.stage, "[" + strings.Join(tfPolicyStages, "|") + "]"}, "stage", "The stage of a Terraform run "+
		"to judge the policies at: setup is for module and provider policies that have to be judged while Terraform initialises.")
}

func (f *tfPolicyFlags) addExclude(command *cobra.Command) {
	command.Flags().Var(namedList{&f.exclude, "RULE"}, "exclude", "A rule to leave out, as "+
		brand.Suggest("terraform policy lint --help")+" lists them. Repeatable.")
}

func (f *tfPolicyFlags) addTesting(command *cobra.Command) {
	flags := command.Flags()
	flags.BoolVar(&f.allowUntested, "allow-untested", false, "Only warn about policies with no tests, or with a condition or a "+
		"filter that no test depends on.")
	flags.Var(namedList{&f.inputs, "NAME=VALUE"}, "input", "A value for an input of the policies while they are tested. Repeatable.")
	flags.Var(namedText{&f.inputFile, "FILE"}, "input-file", "A file of values for the inputs while the policies are tested, each "+
		"written as name = value.")
}

func tfPolicyCheck(rt *Runtime) *cobra.Command {
	flags := &tfPolicyFlags{}
	command := flags.command(rt, "check",
		"Run every check on Terraform policies and their tests, with what they find in one list.",
		"In this order: fmt --check, lint, validate and test. Each runs whatever those before it found, but tests are not run "+
			"on policies that are not valid.\n\n"+
			"Needs tfpolicy, and terraform or OpenTofu's tofu, on PATH. tfpolicy asks the provider registry for the schemas of "+
			"the providers; nothing signs in, and no plan is read.\n\n"+
			"Exits 3 when it finds anything, so a pipeline can gate on it, and 1 when it finds nothing but could not check "+
			"every folder.",
		func(output render.Output, tree *tfpolicy.Tree, settings tfpolicy.Settings) error {
			formatter, err := terraform.RequireFormatter(rt.lookPath(), rt.runner())
			if err != nil {
				return err
			}
			judge, err := terraform.Tfpolicy(rt.lookPath(), rt.runner())
			if err != nil {
				return err
			}
			report, err := clearingUp(rt.Ctx(), func(ctx context.Context) (tfpolicy.Report, error) {
				return tfpolicy.Check(ctx, tree, tfpolicy.Tools{Formatter: formatter, Tfpolicy: judge}, settings, flags.exclude)
			})
			if err != nil {
				return err
			}
			return flags.show(rt, output, report, tfPolicyCounts(tree, true))
		})
	flags.addTests(command)
	flags.addStage(command)
	flags.addExclude(command)
	flags.addTesting(command)
	return command
}

func tfPolicyLint(rt *Runtime) *cobra.Command {
	rules := make([]string, len(tfpolicy.Rules))
	for index, rule := range tfpolicy.Rules {
		rules[index] = "- " + rule.Name + ": " + rule.Asks
	}
	flags := &tfPolicyFlags{}
	command := flags.command(rt, "lint",
		"Check Terraform policies and their tests against the Libre DevOps standard, most of which tfpolicy accepts a policy without.",
		"The rules, by the names --exclude takes:\n\n"+strings.Join(rules, "\n")+"\n\n"+
			"The files are only read, so no tool is needed. The standard is at "+
			"https://libredevops.org/docs/documents/terraform-policy-standards.\n\n"+
			"Exits 3 when a rule is broken.",
		func(output render.Output, tree *tfpolicy.Tree, _ tfpolicy.Settings) error {
			report, err := tfpolicy.Lint(tree, flags.exclude)
			if err != nil {
				return err
			}
			return flags.show(rt, output, report, tfPolicyCounts(tree, true))
		})
	flags.addTests(command)
	flags.addExclude(command)
	return command
}

func tfPolicyValidate(rt *Runtime) *cobra.Command {
	flags := &tfPolicyFlags{}
	command := flags.command(rt, "validate",
		"Run tfpolicy validate on every folder that holds Terraform policies.",
		"tfpolicy reads one folder at a time, never looks below it, and passes a folder with no policies in it; here that is "+
			"an error. What it says of a folder that fails goes to stderr.\n\n"+
			"Needs tfpolicy on PATH, which asks the provider registry for the schemas of the providers. Exits 3 when any policy "+
			"is not valid.",
		func(output render.Output, tree *tfpolicy.Tree, settings tfpolicy.Settings) error {
			return flags.judge(rt, output, tree, settings, tfpolicy.Validate, false)
		})
	flags.addStage(command)
	return command
}

func tfPolicyTest(rt *Runtime) *cobra.Command {
	flags := &tfPolicyFlags{}
	command := flags.command(rt, "test",
		"Run tfpolicy test on every folder that holds Terraform policies, then check that the tests would notice each policy going "+
			"wrong.",
		"tfpolicy passes a folder with no tests, and a test that expects a failure and gets it from another policy. So once a "+
			"folder's tests pass, they are run again in a copy: with each condition fixed to true, then to false, and each filter "+
			"to true, one at a time. Tests that still pass depend on none of it, and that is a finding. The files themselves are "+
			"never changed.\n\n"+
			"Needs tfpolicy on PATH, which asks the provider registry for the schemas of the providers. Exits 3 when a test fails, "+
			"never runs, or is missing, and 1 when it finds none of these but could not check every folder.",
		func(output render.Output, tree *tfpolicy.Tree, settings tfpolicy.Settings) error {
			return flags.judge(rt, output, tree, settings, tfpolicy.RunTests, true)
		})
	flags.addTests(command)
	flags.addStage(command)
	flags.addTesting(command)
	return command
}

func tfPolicyFmt(rt *Runtime) *cobra.Command {
	flags := &tfPolicyFlags{}
	var check bool
	command := flags.command(rt, "fmt",
		"Give Terraform policies and their tests the layout of terraform fmt, which passes over them.",
		"terraform fmt is terraform's, or OpenTofu's tofu when terraform is not on PATH. When it cannot read a file, none is "+
			"changed. --check changes nothing and exits 3 when a file is not formatted, for a pipeline.",
		func(output render.Output, tree *tfpolicy.Tree, _ tfpolicy.Settings) error {
			tool, err := terraform.RequireFormatter(rt.lookPath(), rt.runner())
			if err != nil {
				return err
			}
			laid, err := clearingUp(rt.Ctx(), func(ctx context.Context) ([]tfpolicy.Laid, error) {
				return tfpolicy.Format(ctx, tool, tree, !check)
			})
			if err != nil {
				return err
			}
			return showLaid(rt, output, laid, check)
		})
	flags.addTests(command)
	command.Flags().BoolVar(&check, "check", false, "Change nothing: say which would change, and exit 3 if any.")
	return command
}

func showLaid(rt *Runtime, output render.Output, laid []tfpolicy.Laid, check bool) error {
	rows := make([][]render.Cell, len(laid))
	records := make([]any, len(laid))
	changes := 0
	for index, item := range laid {
		state, colour := "formatted", "green"
		if !item.Formatted() {
			changes++
			if state = "changed"; check {
				state, colour = "not formatted", "yellow"
			}
		}
		rows[index] = []render.Cell{render.Plain(item.Path), render.Coloured(state, colour)}
		records[index] = map[string]any{"file": item.Path, "state": state}
	}
	if err := rt.Console.Emit(output, []string{"FILE", "STATE"}, rows, records); err != nil {
		return err
	}
	if !check {
		rt.Console.Note("changed %d of %d; the rest were formatted", changes, len(laid))
		return nil
	}
	if changes == 0 {
		rt.Console.Note("0 of %d not formatted", len(laid))
		return nil
	}
	rt.Console.Note("%d of %d not formatted: run without --check", changes, len(laid))
	return Attention
}

// judge runs tfpolicy on every folder, as run does, and shows what that finds. withTests says
// whether the tests are among what was looked at.
func (f *tfPolicyFlags) judge(rt *Runtime, output render.Output, tree *tfpolicy.Tree, settings tfpolicy.Settings,
	run func(context.Context, *process.Command, *tfpolicy.Tree, tfpolicy.Settings) (tfpolicy.Report, error), withTests bool) error {
	tool, err := terraform.Tfpolicy(rt.lookPath(), rt.runner())
	if err != nil {
		return err
	}
	report, err := clearingUp(rt.Ctx(), func(ctx context.Context) (tfpolicy.Report, error) {
		return run(ctx, tool, tree, settings)
	})
	if err != nil {
		return err
	}
	return f.show(rt, output, report, tfPolicyCounts(tree, withTests))
}

// show is what was found, a row each, then the warnings, what was looked at, and what could
// not be checked. The run exits 3 when anything was found, apart from what --allow-untested
// makes a warning, and 1 when nothing was but not all could be checked.
func (f *tfPolicyFlags) show(rt *Runtime, output render.Output, report tfpolicy.Report, lookedAt string) error {
	for _, words := range report.Said {
		if words != "" {
			rt.Console.ToolOutput(words)
		}
	}
	rows, records, warnings := [][]render.Cell{}, []any{}, report.Warnings
	for _, finding := range report.Findings {
		if f.allowUntested && finding.Untested() {
			warnings = append(warnings, finding.Place()+": "+finding.Message)
			continue
		}
		rows = append(rows, []render.Cell{render.Plain(finding.Place()), render.Coloured(finding.Rule, "yellow"), render.Plain(finding.Message)})
		records = append(records, map[string]any{"check": finding.Check, "file": finding.Path, "line": orNilInt(finding.Line),
			"rule": finding.Rule, "message": finding.Message})
	}
	if err := rt.Console.Emit(output, []string{"FILE", "RULE", "MESSAGE"}, rows, records); err != nil {
		return err
	}
	for _, warning := range warnings {
		rt.Console.Warn("%s", warning)
	}
	found := "no findings"
	if len(rows) > 0 {
		found = counted(len(rows), "finding", "findings")
	}
	rt.Console.Note("looked at %s: %s", lookedAt, found)
	for _, err := range report.Errors {
		rt.Console.Error(err.Error(), errs.HintOf(err))
	}
	switch {
	case len(rows) > 0:
		return Attention
	case len(report.Errors) > 0:
		return &ExitStatus{Code: ExitError}
	}
	return nil
}

// tfPolicyCounts is how many folders, policies and, if withTests is set, test files there are,
// such as "1 folder, 7 policies and 2 test files".
func tfPolicyCounts(tree *tfpolicy.Tree, withTests bool) string {
	policies, tests := 0, 0
	for _, folder := range tree.Folders {
		for _, source := range folder.Policies {
			policies += len(source.Policies())
		}
	}
	for _, source := range tree.Sources {
		if source.IsTest() {
			tests++
		}
	}
	folders, judged := counted(len(tree.Folders), "folder", "folders"), counted(policies, "policy", "policies")
	if !withTests {
		return folders + " and " + judged
	}
	return folders + ", " + judged + " and " + counted(tests, "test file", "test files")
}

func counted(number int, one, many string) string {
	if number == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", number, many)
}

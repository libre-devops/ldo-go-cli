package policy

import (
	"context"
	"fmt"
	"os"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// tfpolicy run on each folder of policies. It judges the policies and mocks of them, never a
// plan. What it prints is for people, so its exit code says how a run ended, and its text is
// passed on as it is.

// Settings are what tfpolicy is told: the stage to judge the policies for, and values for
// their inputs, which only the tests take.
type Settings struct {
	stage     string
	inputs    []string
	inputFile string
}

// NewSettings are those for a stage, plan or setup, and inputs, each a NAME=VALUE, or in
// inputFile unless that is "". An Input error when the file is not there, as tfpolicy says
// nothing about that.
func NewSettings(stage string, inputs []string, inputFile string) (Settings, error) {
	if inputFile != "" && !pathlib.IsFile(inputFile) {
		what := "no such file"
		if _, err := os.Stat(inputFile); err == nil {
			what = "not a file"
		}
		return Settings{}, errs.Inputf("%s: %s", what, inputFile).
			WithHint("name a file of values for the inputs; tfpolicy ignores one that is not there")
	}
	return Settings{stage, inputs, inputFile}, nil
}

// Validate is tfpolicy validate on each folder of policies.
func Validate(ctx context.Context, tool *process.Command, tree *Tree, settings Settings) (Report, error) {
	report := Report{}
	for _, folder := range tree.Folders {
		outcome, err := tool.Attempt(ctx, "validate", "--policies="+folder.Path, "--evaluation-stage="+settings.stage)
		if err != nil {
			return Report{}, err
		}
		if outcome.Code != 0 {
			report.fails(folder, checkValidate, NotValid, "policies are not valid, or could not be checked", outcome)
		}
	}
	return report, nil
}

// RunTests is tfpolicy test on each folder of policies; for one whose tests pass, whether they
// would notice a policy going wrong; and the tests that no folder of policies has. When what
// the tests of a folder prove cannot be checked, that is one of the report's Errors, and the
// others are checked.
func RunTests(ctx context.Context, tool *process.Command, tree *Tree, settings Settings) (Report, error) {
	options := []string{"--evaluation-stage=" + settings.stage}
	for _, pair := range settings.inputs {
		options = append(options, "--input="+pair)
	}
	if settings.inputFile != "" {
		options = append(options, "--input-file="+settings.inputFile)
	}
	run := func(policies, tests string) (process.Outcome, error) {
		return tool.Attempt(ctx, append([]string{"test", "--policies=" + policies, "--tests=" + tests}, options...)...)
	}
	report := Report{}
	for _, folder := range tree.Folders {
		if len(folder.Tests) == 0 {
			report.Findings = append(report.Findings, withoutTests(folder, tree))
			continue
		}
		outcome, err := run(folder.Path, folder.TestsPath)
		if err != nil {
			return Report{}, err
		}
		if outcome.Code != 0 {
			report.fails(folder, checkTest, TestsFail, "tests fail, or could not be run", outcome)
			continue
		}
		unproved, err := prove(folder, run)
		if ctx.Err() != nil { // the whole run is stopped
			return Report{}, ctx.Err()
		}
		if err != nil {
			report.Errors = append(report.Errors, errs.Commandf("%s: %s", folder.Path, err).WithHint("%s", errs.HintOf(err)))
		}
		report.Findings = append(report.Findings, unproved...)
	}
	report.Findings = append(report.Findings, neverRun(tree)...)
	return report, nil
}

// fails adds that tfpolicy said no to a folder, and what it said.
func (r *Report) fails(folder Folder, check, rule, what string, outcome process.Outcome) {
	message := fmt.Sprintf("%s (exit %d). Put right what tfpolicy says.", what, outcome.Code)
	r.Findings = append(r.Findings, Finding{Check: check, Path: folder.Path, Rule: rule, Message: message})
	r.Said = append(r.Said, outcome.Text())
}

func withoutTests(folder Folder, tree *Tree) Finding {
	what := "Add a file ending " + TestEnding + " in " + folder.TestsPath + "."
	for _, link := range tree.Links {
		if _, is := within(link, folder.TestsPath); is {
			what = link + " is a link, which is not followed."
		}
	}
	return Finding{Check: checkTest, Path: folder.Path, Rule: NoTests, Message: "there are no tests for these policies. " + what}
}

// neverRun is a finding for each test file that belongs to no folder of policies.
func neverRun(tree *Tree) []Finding {
	place := "to the same place below " + tree.TestsRoot + " as its policies have below " + tree.Root
	if tree.TestsRoot == tree.Root {
		place = "beside the policies it tests"
	}
	var findings []Finding
	for _, stray := range tree.Strays {
		findings = append(findings, Finding{Check: checkTest, Path: stray.Path, Rule: TestsNeverRun,
			Message: "it belongs to no folder of policies, so it never runs. Move it " + place + "."})
	}
	return findings
}

// Package policy checks Terraform policies (files ending .policy.hcl) and their tests
// (.policytest.hcl) offline: their layout, what the Libre DevOps standard asks for,
// tfpolicy's own validation and tests, and whether a test would notice each policy going
// wrong. No plan is read, and nothing here judges one. tfpolicy and terraform are not part of
// this tool: they are found on PATH. Local files only: nothing to sign in to.
package policy

import (
	"context"

	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// Tools are the programs that Check runs.
type Tools struct {
	Formatter *process.Command
	Tfpolicy  *process.Command
}

// Check is every check in one go: the layout, the standard, tfpolicy's validation, then the
// tests and what they prove. Each runs whatever those before it found, but no tests of
// policies that are not valid, as tfpolicy would not run them. exclude is the rules of Lint
// to leave out.
func Check(ctx context.Context, tree *Tree, tools Tools, settings Settings, exclude []string) (Report, error) {
	standard, err := Lint(tree, exclude) // first, as it refuses a rule that is not one
	if err != nil {
		return Report{}, err
	}
	report, err := unformatted(ctx, tools.Formatter, tree)
	if err != nil {
		return Report{}, err
	}
	valid, err := Validate(ctx, tools.Tfpolicy, tree, settings)
	if err != nil {
		return Report{}, err
	}
	report.add(standard, valid)
	if len(valid.Findings) > 0 {
		report.add(Report{Warnings: []string{"tests not run, because the policies are not valid"}})
		return report, nil
	}
	tested, err := RunTests(ctx, tools.Tfpolicy, tree, settings)
	if err != nil {
		return Report{}, err
	}
	report.add(tested)
	return report, nil
}

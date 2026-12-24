package policy

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
)

// checking is Check on the policies in the current folder, with tools; with runs them, when
// it is not nil.
func checking(t *testing.T, tools *terraformfake.Tools, with process.Runner, exclude ...string) (Report, error) {
	t.Helper()
	return Check(t.Context(), found(t, Policies, ""), Tools{formatter(t, tools, with), tfpolicyTool(t, tools, with)}, plan(t), exclude)
}

func checked(t *testing.T, exclude ...string) Report {
	t.Helper()
	report, err := checking(t, terraformfake.New("terraform", "tfpolicy"), nil, exclude...)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestPoliciesThatPassHaveNoFindings(t *testing.T) {
	temporary(t)
	here(t, nil)
	same(t, checked(t), Report{})
}

func TestEveryCheckRunsWhateverTheOthersFound(t *testing.T) {
	here(t, map[string]string{
		"policies/modules.policy.hcl":  strings.Replace(terraformfake.Policy{Name: "Wrong"}.Text(), "{\n", "{ \n", 1),
		"tests/modules.policytest.hcl": terraformfake.Tests(terraformfake.Unversioned),
	})
	same(t, rules(checked(t)), lines(
		"policies/modules.policy.hcl not_formatted",
		"policies/modules.policy.hcl:1 name_not_snake_case",
		"policies/modules.policy.hcl:5 condition_can_be_false",
	))
	same(t, rules(checked(t, "name_not_snake_case")), lines(
		"policies/modules.policy.hcl not_formatted",
		"policies/modules.policy.hcl:5 condition_can_be_false",
	))
}

func TestTestsAreLeftOutWhenAnyFolderOfPoliciesIsNotValid(t *testing.T) {
	here(t, nil)
	odd := terraformfake.Policy{Name: "Odd", Condition: terraformfake.Nonsense + " == 1"}.Text()
	terraformfake.WritePolicies(t, ".", map[string]string{"policies/deep/more.policy.hcl": odd})
	tools := terraformfake.New("terraform", "tfpolicy")
	report, err := checking(t, tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	same(t, rules(report), lines("policies/deep/more.policy.hcl:1 name_not_snake_case", "policies/deep not_valid"))
	same(t, report.Said, []string{"Failure!\nError: more.policy.hcl is not valid"})
	same(t, report.Warnings, []string{"tests not run, because the policies are not valid"})
	for _, call := range tools.Calls() {
		if call[1] == "test" {
			t.Errorf("the tests are run: %v", call)
		}
	}
}

func TestARuleThereIsNotIsRefusedBeforeAnythingRuns(t *testing.T) {
	here(t, nil)
	tools := terraformfake.New("terraform", "tfpolicy")
	if _, err := checking(t, tools, nil, "nope"); !errs.Is(err, errs.Input) || !strings.HasPrefix(err.Error(), "Unknown rule: nope. ") {
		t.Error(err)
	}
	same(t, len(tools.Calls()), 0)
}

func TestAToolThatStopsWorkingStopsTheWholeCheck(t *testing.T) {
	here(t, nil)
	for allowed := range 3 { // the format, the validation, the tests
		tools, count := terraformfake.New("terraform", "tfpolicy"), 0
		stops := runner(func(request process.Request) (process.Result, error) {
			if count++; count > allowed {
				return process.Result{}, os.ErrPermission
			}
			return tools.Run(context.Background(), request)
		})
		if report, err := checking(t, tools, stops); !errs.Is(err, errs.Command) || len(report.Findings) != 0 {
			t.Errorf("after %d runs: %+v %v", allowed, report, err)
		}
	}
}

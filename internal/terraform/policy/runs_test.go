package policy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
)

// made is a policy with a condition.
func made(condition string) string { return terraformfake.Policy{Condition: condition}.Text() }

// notValid is a policy tfpolicy refuses.
var notValid = made(terraformfake.Nonsense + " == 1")

// tfpolicyTool is tfpolicy as tools have it; run by with, when that is not nil.
func tfpolicyTool(t *testing.T, tools *terraformfake.Tools, with process.Runner) *process.Command {
	t.Helper()
	if with == nil {
		with = tools
	}
	tool, err := terraform.Tfpolicy(tools.LookPath, with)
	if err != nil {
		t.Fatal(err)
	}
	return tool
}

func settings(t *testing.T, stage string, inputs []string, inputFile string) Settings {
	t.Helper()
	made, err := NewSettings(stage, inputs, inputFile)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func plan(t *testing.T) Settings { return settings(t, "plan", nil, "") }

func tested(t *testing.T, tree *Tree) Report {
	t.Helper()
	report, err := RunTests(t.Context(), tfpolicyTool(t, terraformfake.New("tfpolicy"), nil), tree, plan(t))
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestValidateRunsOnceForEachFolderThatHoldsPolicies(t *testing.T) {
	here(t, map[string]string{
		"policies/a.policy.hcl":      pinned,
		"policies/deep/b.policy.hcl": notValid,
		"policies/none/README.md":    "",
		"policies/last/c.policy.hcl": notValid,
	})
	tools := terraformfake.New("tfpolicy")
	report, err := Validate(t.Context(), tfpolicyTool(t, tools, nil), found(t, Policies, ""), settings(t, "setup", nil, ""))
	if err != nil {
		t.Fatal(err)
	}
	message := "policies are not valid, or could not be checked (exit 1). Put right what tfpolicy says."
	same(t, report, Report{
		Findings: []Finding{
			{checkValidate, filepath.Join("policies", "deep"), 0, NotValid, message},
			{checkValidate, filepath.Join("policies", "last"), 0, NotValid, message},
		},
		// Its results, then what is wrong, without the colour.
		Said: []string{"Failure!\nError: b.policy.hcl is not valid", "Failure!\nError: c.policy.hcl is not valid"},
	})
	calls := []string{}
	for _, call := range tools.Calls() {
		calls = append(calls, strings.Join(call, " "))
	}
	same(t, lines(calls...), lines(
		"/usr/bin/tfpolicy validate --policies=policies --evaluation-stage=setup",
		"/usr/bin/tfpolicy validate --policies=policies/deep --evaluation-stage=setup",
		"/usr/bin/tfpolicy validate --policies=policies/last --evaluation-stage=setup",
	))
}

func TestTestsGetTheStageAndTheInputsAlsoInTheCopies(t *testing.T) {
	here(t, nil)
	terraformfake.WritePolicies(t, ".", map[string]string{"in.tfvars": "a = 1\n"})
	tools := terraformfake.New("tfpolicy")
	report, err := RunTests(t.Context(), tfpolicyTool(t, tools, nil), found(t, Policies, ""), settings(t, "plan", []string{"a=b=c", "d="}, "in.tfvars"))
	if err != nil || len(report.Findings) != 0 {
		t.Fatal(report, err)
	}
	calls := tools.Calls()
	same(t, strings.Join(calls[0], " "), "/usr/bin/tfpolicy test --policies=policies --tests=tests --evaluation-stage=plan "+
		"--input=a=b=c --input=d= --input-file=in.tfvars")
	same(t, len(calls), 4) // as it is, then in a copy: untouched, true and false
	for _, call := range calls {
		same(t, call[4:], calls[0][4:])
	}
}

func TestWhatIsWrongWithTheTestsIsFoundFolderByFolder(t *testing.T) {
	good, bad := terraformfake.Versioned, terraformfake.Unversioned
	wrong := terraformfake.Mock{Name: "versioned", Version: "null"}
	here(t, map[string]string{
		"policies/fail/a.policy.hcl":  pinned,
		"policies/gap/a.policy.hcl":   pinned,
		"policies/good/a.policy.hcl":  pinned,
		"policies/none/a.policy.hcl":  pinned,
		"tests/fail/a.policytest.hcl": terraformfake.Tests(wrong, bad),
		"tests/gap/a.policytest.hcl":  terraformfake.Tests(bad),
		"tests/good/a.policytest.hcl": terraformfake.Tests(good, bad),
		"tests/lost/a.policytest.hcl": noMocks,
	})
	report := tested(t, found(t, Policies, ""))
	same(t, rules(report), lines(
		"policies/fail tests_fail",
		"policies/gap/a.policy.hcl:5 condition_can_be_false",
		"policies/none no_tests",
		"tests/lost/a.policytest.hcl tests_never_run",
	))
	same(t, strings.Join(report.Said, "\n"), strings.Join([]string{
		" # a.policytest.hcl... running",
		"   # module." + terraformfake.PolicyModule + "...",
		"fail",
		"   # module." + terraformfake.PolicyModule + "...",
		"pass",
		" # a.policytest.hcl... fail",
		"Error: versioned is not as expected",
	}, "\n"))
	messages := []string{}
	for _, finding := range report.Findings {
		if messages = append(messages, finding.Message); finding.Check != "test" {
			t.Errorf("%+v is not found by the tests", finding)
		}
	}
	same(t, lines(messages...), lines(
		"tests fail, or could not be run (exit 1). Put right what tfpolicy says.",
		"no test depends on the condition of 'pinned' passing. Add one that meets it.",
		"there are no tests for these policies. Add a file ending .policytest.hcl in tests/none.",
		"it belongs to no folder of policies, so it never runs. Move it to the same place below tests as its policies have below policies.",
	))
	same(t, len(report.Errors), 0)
}

func TestPoliciesWhoseTestsOnlyALinkLeadsToAreToldSo(t *testing.T) {
	here(t, nil)
	terraformfake.WritePolicies(t, ".", map[string]string{"policies/net/deep/a.policy.hcl": pinned})
	tree := found(t, Policies, "")
	tree.Links = []string{filepath.Join("tests", "net"), filepath.Join("tests", "x")}
	report := tested(t, tree)
	same(t, rules(report), "policies/net/deep no_tests")
	same(t, lines(report.Findings[0].Message), "there are no tests for these policies. tests/net is a link, which is not followed.")
}

func TestALostTestBesideThePoliciesIsToldToGoToThem(t *testing.T) {
	here(t, map[string]string{"p/a.policy.hcl": pinned, "p/lost/a.policytest.hcl": noMocks})
	report := tested(t, found(t, "p", ""))
	same(t, rules(report), lines("p no_tests", "p/lost/a.policytest.hcl tests_never_run"))
	same(t, report.Findings[1].Message, "it belongs to no folder of policies, so it never runs. Move it beside the policies it tests.")
}

func TestAnErrorInTheProofOfOneFolderLeavesTheOthersChecked(t *testing.T) {
	files := map[string]string{}
	for _, name := range []string{"a", "b", "c"} {
		files["policies/"+name+"/x.policy.hcl"] = pinned
		files["tests/"+name+"/x.policytest.hcl"] = terraformfake.Tests(terraformfake.Versioned)
	}
	here(t, files)
	tools := terraformfake.New("tfpolicy")
	silent := runner(func(request process.Request) (process.Result, error) {
		if strings.Contains(request.Args[1], "tfpolicy-") && filepath.Base(request.Args[1]) == "b" {
			return process.Result{ExitCode: 1, Stderr: "the registry did not answer"}, nil
		}
		return tools.Run(t.Context(), request)
	})
	report, err := RunTests(t.Context(), tfpolicyTool(t, tools, silent), found(t, Policies, ""), plan(t))
	if err != nil {
		t.Fatal(err)
	}
	same(t, rules(report), lines("policies/a/x.policy.hcl:5 condition_can_be_true", "policies/c/x.policy.hcl:5 condition_can_be_true"))
	if len(report.Errors) != 1 || !errs.Is(report.Errors[0], errs.Command) {
		t.Fatal(report.Errors)
	}
	same(t, lines(report.Errors[0].Error()), "policies/b: the tests pass where they are but not in a copy, "+
		"so what they prove cannot be checked: the registry did not answer")
	same(t, errs.HintOf(report.Errors[0]), "they may read a file that is neither a policy, a test nor a plugin")
}

func TestAToolThatCannotBeRunIsAnErrorForTheWholeRun(t *testing.T) {
	here(t, nil)
	tree := found(t, Policies, "")
	refuses := tfpolicyTool(t, terraformfake.New("tfpolicy"), runner(func(process.Request) (process.Result, error) {
		return process.Result{}, os.ErrPermission
	}))
	_, validating := Validate(t.Context(), refuses, tree, plan(t))
	_, testing := RunTests(t.Context(), refuses, tree, plan(t))
	for _, err := range []error{validating, testing} {
		if !errs.Is(err, errs.Command) || !strings.HasPrefix(err.Error(), "tfpolicy could not be run: ") {
			t.Error(err)
		}
	}
}

func TestARunThatIsStoppedInTheProofIsStoppedAsAWhole(t *testing.T) {
	folder := temporary(t)
	here(t, nil)
	ctx, stopNow := context.WithCancel(t.Context())
	tools := terraformfake.New("tfpolicy")
	stopped := runner(func(request process.Request) (process.Result, error) {
		if strings.Contains(request.Args[1], folder) {
			stopNow()
		}
		return tools.Run(ctx, request)
	})
	report, err := RunTests(ctx, tfpolicyTool(t, tools, stopped), found(t, Policies, ""), plan(t))
	if !errors.Is(err, context.Canceled) || len(report.Errors) != 0 {
		t.Error(report, err)
	}
}

func TestAnInputFileThatIsNotThereIsAnError(t *testing.T) {
	here(t, nil)
	for path, want := range map[string]string{"none.tfvars": "no such file: none.tfvars", ".": "not a file: ."} {
		if _, err := NewSettings("plan", nil, path); !errs.Is(err, errs.Input) || err.Error() != want || errs.HintOf(err) == "" {
			t.Errorf("%s: %v", path, err)
		}
	}
}

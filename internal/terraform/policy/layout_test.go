package policy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
)

// untidy is the policy with blanks at the end of a line, which the fake terraform fmt takes
// away.
var untidy = strings.Replace(pinned, "{\n", "{  \n", 1)

// module is policies and tests in the current folder, one of the policies tidy already.
func module(t *testing.T) {
	t.Helper()
	here(t, map[string]string{
		"policies/tidy.policy.hcl":    pinned,
		"policies/untidy.policy.hcl":  untidy,
		"tests/untidy.policytest.hcl": noMocks + "# end \n",
	})
}

// runner runs a program as a test says.
type runner func(request process.Request) (process.Result, error)

func (r runner) Run(_ context.Context, request process.Request) (process.Result, error) {
	return r(request)
}

// formatter is terraform or tofu, whichever tools have; run by with, when that is not nil.
func formatter(t *testing.T, tools *terraformfake.Tools, with process.Runner) *process.Command {
	t.Helper()
	if with == nil {
		with = tools
	}
	tool, err := terraform.RequireFormatter(tools.LookPath, with)
	if err != nil {
		t.Fatal(err)
	}
	return tool
}

func terraformTool(t *testing.T) *process.Command {
	return formatter(t, terraformfake.New("terraform"), nil)
}

func laidOut(t *testing.T, tool *process.Command, write bool) string {
	t.Helper()
	laid, err := Format(t.Context(), tool, found(t, Policies, ""), write)
	if err != nil {
		t.Fatal(err)
	}
	return shown(laid)
}

func shown(laid []Laid) string {
	states := []string{}
	for _, item := range laid {
		state := "changes"
		if item.Formatted() {
			state = "formatted"
		}
		states = append(states, filepath.Base(item.Path)+" "+state)
	}
	return strings.Join(states, ", ")
}

func text(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEveryPolicyAndTestIsFormattedAndNothingElseIsWritten(t *testing.T) {
	module(t)
	before, err := os.Stat("policies/tidy.policy.hcl")
	if err != nil {
		t.Fatal(err)
	}
	same(t, laidOut(t, terraformTool(t), true), "tidy.policy.hcl formatted, untidy.policy.hcl changes, untidy.policytest.hcl changes")
	same(t, text(t, "policies/untidy.policy.hcl"), pinned)
	same(t, text(t, "tests/untidy.policytest.hcl"), noMocks+"# end\n")
	after, err := os.Stat("policies/tidy.policy.hcl")
	if err != nil || !os.SameFile(before, after) {
		t.Errorf("a tidy file is written again: %v", err)
	}
	same(t, laidOut(t, terraformTool(t), true), "tidy.policy.hcl formatted, untidy.policy.hcl formatted, untidy.policytest.hcl formatted")
}

func TestNothingIsWrittenWhenOnlyAskedWhichWouldChange(t *testing.T) {
	module(t)
	same(t, laidOut(t, terraformTool(t), false), "tidy.policy.hcl formatted, untidy.policy.hcl changes, untidy.policytest.hcl changes")
	same(t, text(t, "policies/untidy.policy.hcl"), untidy)
}

func TestTofuFormatsInACopyThatGoesWhenThereIsNoTerraform(t *testing.T) {
	module(t)
	tools := terraformfake.New("tofu")
	laidOut(t, formatter(t, tools, nil), false)
	calls := tools.Calls()
	if len(calls) != 1 || strings.Join(calls[0][:4], " ") != "/usr/bin/tofu fmt -list=false -recursive" {
		t.Fatal(calls)
	}
	folder := calls[0][4]
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("%s is still there: %v", folder, err)
	}
}

func TestAFileKeepsItsMarkItsLineEndsAndItsLink(t *testing.T) {
	module(t)
	crlf := func(text string) string { return "\xef\xbb\xbf" + strings.ReplaceAll(text, "\n", "\r\n") }
	terraformfake.WritePolicies(t, ".", map[string]string{"kept.hcl": crlf(untidy), "policies/.hidden.policy.hcl": crlf(untidy)})
	links(t, map[string]string{"policies/linked.policy.hcl": "../kept.hcl"})
	laidOut(t, terraformTool(t), true)
	same(t, text(t, "kept.hcl"), crlf(pinned))
	same(t, text(t, "policies/.hidden.policy.hcl"), crlf(pinned))
	if to, err := os.Readlink("policies/linked.policy.hcl"); to != "../kept.hcl" {
		t.Errorf("the link is gone: %q %v", to, err)
	}
}

// broken adds a file that neither reads, and one that only terraform refuses.
func broken(t *testing.T) {
	t.Helper()
	module(t)
	terraformfake.WritePolicies(t, ".", map[string]string{
		"policies/open.policy.hcl":    "x " + terraformfake.Refused + " \"\n",
		"policies/refused.policy.hcl": "x " + terraformfake.Refused + " 1\n",
	})
}

func TestWhenOneFileCannotBeReadNoneIsChangedAndTheErrorSaysWhich(t *testing.T) {
	broken(t)
	_, err := Format(t.Context(), terraformTool(t), found(t, Policies, ""), true)
	if !errs.Is(err, errs.Command) || errs.HintOf(err) != "put right what it says, then run it again" {
		t.Fatalf("%v (%s)", err, errs.HintOf(err))
	}
	same(t, lines(err.Error()), lines(
		"terraform fmt cannot read every file, so none is changed:",
		"policies/open.policy.hcl: line 1: a string is not closed",
		"Error: Invalid expression on policies/refused.policy.hcl line 1",
	))
	same(t, text(t, "policies/untidy.policy.hcl"), untidy)
}

func TestACheckFindsEachFileThatWouldChangeOrCannotBeRead(t *testing.T) {
	broken(t)
	report, err := unformatted(t.Context(), terraformTool(t), found(t, Policies, ""))
	if err != nil {
		t.Fatal(err)
	}
	// What cannot be read here is a finding of lint's, so it is left to that.
	changes := "it is not in the layout terraform fmt gives. 'ldo-go terraform policy fmt' puts it right."
	same(t, report, Report{
		Findings: []Finding{
			{checkFmt, filepath.Join("policies", "refused.policy.hcl"), 0, NotFormatted, "terraform fmt cannot read it. Put right what it says."},
			{checkFmt, filepath.Join("policies", "untidy.policy.hcl"), 0, NotFormatted, changes},
			{checkFmt, filepath.Join("tests", "untidy.policytest.hcl"), 0, NotFormatted, changes},
		},
		Said: []string{"Error: Invalid expression on " + filepath.Join("policies", "refused.policy.hcl") + " line 1"},
	})
}

func TestAFormatterThatDoesNotWorkIsAnErrorNotAFinding(t *testing.T) {
	module(t)
	tree := found(t, Policies, "")
	refuses := formatter(t, terraformfake.New("tofu"), runner(func(process.Request) (process.Result, error) {
		return process.Result{ExitCode: 42, Stderr: "no version of tofu\n"}, nil
	}))
	_, err := unformatted(t.Context(), refuses, tree)
	if !errs.Is(err, errs.Command) || err.Error() != "tofu fmt failed: no version of tofu" || errs.HintOf(err) != "check that tofu works by itself" {
		t.Errorf("%v (%s)", err, errs.HintOf(err))
	}
	// One that stops working is an error whichever run that is.
	for allowed := range 3 {
		count := 0
		stops := formatter(t, terraformfake.New("tofu"), runner(func(request process.Request) (process.Result, error) {
			if count++; count > allowed {
				return process.Result{}, os.ErrPermission
			}
			if count == 1 {
				return process.Result{ExitCode: 1}, nil
			}
			return process.Result{}, nil
		}))
		if _, err := Format(t.Context(), stops, tree, true); !errs.Is(err, errs.Command) || !strings.HasPrefix(err.Error(), "tofu could not be run: ") {
			t.Errorf("after %d runs: %v", allowed, err)
		}
	}
}

func TestFilesThatFormatOneAtATimeAreFormatted(t *testing.T) {
	module(t)
	tools := terraformfake.New("terraform")
	failsTogether := runner(func(request process.Request) (process.Result, error) {
		if request.Args[len(request.Args)-1] == "-recursive" {
			return process.Result{ExitCode: 1, Stderr: "stopped\n"}, nil
		}
		return tools.Run(t.Context(), request)
	})
	same(t, laidOut(t, formatter(t, tools, failsTogether), false), "tidy.policy.hcl formatted, untidy.policy.hcl changes, untidy.policytest.hcl changes")
}

func TestTerraformIsToldWhereTheCurrentFolderReallyIs(t *testing.T) {
	module(t)
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	really, err := filepath.EvalSymlinks(folder) // the temporary folder can have a link in it too
	if err != nil {
		t.Fatal(err)
	}
	links(t, map[string]string{"linked": "."})
	t.Chdir("linked")
	tools, told := terraformfake.New("terraform"), []string{}
	laidOut(t, formatter(t, tools, runner(func(request process.Request) (process.Result, error) {
		told = append(told, request.Env...)
		return tools.Run(t.Context(), request)
	})), false)
	same(t, told, []string{"PWD=" + really})
}

func TestAFileThatIsNotTextStopsTheFormattingOfAll(t *testing.T) {
	module(t)
	terraformfake.WritePolicies(t, ".", map[string]string{"policies/latin.policy.hcl": "# caf\xe9\n"})
	_, err := Format(t.Context(), terraformTool(t), found(t, Policies, ""), true)
	if !errs.Is(err, errs.Input) || lines(err.Error()) != "policies/latin.policy.hcl is not UTF-8 text" {
		t.Error(err)
	}
	same(t, text(t, "policies/untidy.policy.hcl"), untidy)
}

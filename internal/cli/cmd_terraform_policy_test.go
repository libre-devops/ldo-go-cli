package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
	"github.com/libre-devops/ldo-go-cli/internal/terraform"
	tfpolicy "github.com/libre-devops/ldo-go-cli/internal/terraform/policy"
)

const (
	policyFile     = "policies/modules.policy.hcl"
	policyTestFile = "tests/modules.policytest.hcl"
)

var (
	pinned = terraformfake.Policy{}.Text()
	// untidy has a blank at the end of a line, which the fake terraform fmt takes away.
	untidy = strings.Replace(pinned, "{\n", "{ \n", 1)
	// notValid is what the fake tfpolicy refuses.
	notValid = terraformfake.Policy{Condition: terraformfake.Nonsense + " == 1"}.Text()
	// onlyGood is tests that nothing fails, and both is tests that prove the policy.
	onlyGood = terraformfake.Tests(terraformfake.Versioned)
	both     = terraformfake.Tests(terraformfake.Versioned, terraformfake.Unversioned)
)

// policyHarness is a harness in a module whose policy is proved by its tests, with every tool
// on its PATH.
func policyHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, nil)
	h.has("terraform", "tfpolicy")
	folder := t.TempDir()
	t.Chdir(folder)
	terraformfake.WritePolicies(t, folder, nil)
	return h
}

// has puts tools, and no others, on the PATH.
func (h *harness) has(present ...string) *terraformfake.Tools {
	tools := terraformfake.New(present...)
	h.rt.LookPath, h.rt.Runner = tools.LookPath, tools
	return tools
}

// policy runs a policy command that must exit code.
func (h *harness) policy(code int, args ...string) {
	h.t.Helper()
	h.fails(code, append([]string{"terraform", "policy"}, args...)...)
}

// said is what the last command wrote to stderr, with every path as Linux writes it.
func (h *harness) said() string { return filepath.ToSlash(h.err.String()) }

// found is each finding the last command printed with -o json, in short.
func (h *harness) found() string {
	h.t.Helper()
	var records []struct {
		Check, File, Rule, Message string
		Line                       *int
	}
	if err := json.Unmarshal(h.out.Bytes(), &records); err != nil {
		h.t.Fatalf("%v in %s", err, h.out)
	}
	lines := []string{}
	for _, record := range records {
		place := filepath.ToSlash(record.File)
		if record.Line != nil {
			place += ":" + strconv.Itoa(*record.Line)
		}
		if record.Message == "" {
			h.t.Errorf("%s has no message", record.Rule)
		}
		lines = append(lines, record.Check+" "+place+" "+record.Rule)
	}
	return strings.Join(lines, "\n")
}

func (h *harness) finds(want ...string) {
	h.t.Helper()
	if got := h.found(); got != strings.Join(want, "\n") {
		h.t.Errorf("found\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func (h *harness) says(want ...string) {
	h.t.Helper()
	if got := h.said(); got != strings.Join(want, "\n")+"\n" {
		h.t.Errorf("said\n%s\nwant\n%s", got, strings.Join(want, "\n"))
	}
}

func change(t *testing.T, path, text string) {
	t.Helper()
	terraformfake.WritePolicies(t, ".", map[string]string{path: text})
}

func TestPoliciesWithNothingWrongExit0WithAnEmptyList(t *testing.T) {
	h := policyHarness(t)
	for command, lookedAt := range map[string]string{
		"check": "1 folder, 1 policy and 1 test file", "lint": "1 folder, 1 policy and 1 test file",
		"validate": "1 folder and 1 policy", "test": "1 folder, 1 policy and 1 test file",
	} {
		h.policy(0, command, "-o", "json")
		if strings.TrimSpace(h.out.String()) != "[]" {
			t.Errorf("%s: %s", command, h.out)
		}
		h.says("looked at " + lookedAt + ": no findings")
	}
}

func TestCheckPutsEveryFindingInOneList(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, strings.Replace(untidy, `"pinned"`, `"Pinned"`, 1))
	change(t, policyTestFile, onlyGood)
	h.policy(3, "check", "-o", "json")
	h.finds("fmt "+policyFile+" not_formatted", "lint "+policyFile+":1 name_not_snake_case", "test "+policyFile+":5 condition_can_be_true")
	h.says("looked at 1 folder, 1 policy and 1 test file: 3 findings")
	h.policy(3, "check", "--exclude", "name_not_snake_case", "-o", "json")
	h.finds("fmt "+policyFile+" not_formatted", "test "+policyFile+":5 condition_can_be_true")
}

func TestATableOfFindingsHasTheLineAfterTheFile(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, terraformfake.Policy{Name: "Pinned"}.Text())
	h.policy(3, "lint")
	lines := strings.Split(strings.TrimSpace(filepath.ToSlash(h.out.String())), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "FILE RULE MESSAGE" ||
		strings.Join(strings.Fields(lines[2])[:2], " ") != policyFile+":1 name_not_snake_case" {
		t.Error(h.out)
	}
	h.says("looked at 1 folder, 1 policy and 1 test file: 1 finding")
}

func TestFindingsSortAndGoOutInEveryShape(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, terraformfake.Policy{Name: "Pinned", NoEnforce: true}.Text())
	h.policy(3, "lint", "--sort", "rule", "-o", "tsv")
	rules := []string{}
	for _, line := range strings.Split(strings.TrimSpace(h.out.String()), "\n") {
		rules = append(rules, strings.Split(line, "\t")[1])
	}
	if !slices.Equal(rules, []string{"enforce_missing", "name_not_snake_case"}) {
		t.Error(rules)
	}
	h.policy(3, "lint", "--unique", "file", "-o", "csv")
	if got := strings.Count(h.out.String(), "\n"); got != 2 {
		t.Errorf("%d lines: %s", got, h.out)
	}
	h.policy(3, "lint", "-o", "html")
	contains(t, h.out.String(), "enforce_missing")
}

func TestWhatTfpolicySaysGoesToStderrAndTestsAreLeftOut(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, notValid)
	h.policy(3, "check", "-o", "json")
	h.finds("validate policies not_valid")
	h.says(
		"Failure!",
		"Error: modules.policy.hcl is not valid",
		"warning: tests not run, because the policies are not valid",
		"looked at 1 folder, 1 policy and 1 test file: 1 finding",
	)
}

func TestATfpolicyThatFailsWithoutAWordLeavesNoEmptyLine(t *testing.T) {
	h := policyHarness(t)
	h.rt.Runner = toolRunner(func(context.Context, process.Request) (process.Result, error) {
		return process.Result{ExitCode: 1, Stderr: "\n"}, nil
	})
	h.policy(3, "validate", "-o", "json")
	h.finds("validate policies not_valid")
	h.says("looked at 1 folder and 1 policy: 1 finding")
}

func TestCodesForATerminalGoNowhereElse(t *testing.T) {
	h := policyHarness(t)
	h.rt.Runner = toolRunner(func(context.Context, process.Request) (process.Result, error) {
		return process.Result{ExitCode: 1, Stdout: "\x1b[31mno\x1b[0m\n", Stderr: "\x1b[2K\x1b[?25lwhy\n"}, nil
	})
	h.policy(3, "validate")
	h.says("no", "why", "looked at 1 folder and 1 policy: 1 finding")
	if runtime.GOOS == "windows" {
		return // no name can hold one
	}
	change(t, "p\x1b[31mol/m.policy.hcl", terraformfake.Policy{Name: "Wrong"}.Text())
	h.policy(3, "lint", "p\x1b[31mol", "-o", "csv")
	contains(t, h.out.String(), "\npol/m.policy.hcl:1,")
	h.policy(3, "lint", "p\x1b[31mol", "-o", "json")
	contains(t, h.out.String(), `"file": "p\u001b[31mol/m.policy.hcl"`)
}

func TestInAStructuredLogFormatWhatTfpolicySaysIsARecord(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, notValid)
	h.fails(3, "--log-format", "json", "--log-level", "info", "terraform", "policy", "validate")
	got := []string{}
	for _, line := range strings.Split(strings.TrimSpace(h.err.String()), "\n") {
		var record struct{ Level, Message string }
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("%v in %s", err, line)
		}
		got = append(got, record.Level+" "+record.Message)
	}
	if want := []string{"warning Failure!\nError: modules.policy.hcl is not valid", "info looked at 1 folder and 1 policy: 1 finding"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestAFileThatCannotBeReadIsAFindingAndTheRestAreChecked(t *testing.T) {
	h := policyHarness(t)
	change(t, "policies/open.policy.hcl", "x = 1\ny = \"\n")
	change(t, "policies/z.policy.hcl", terraformfake.Policy{Name: "Wrong"}.Text())
	h.policy(3, "lint", "-o", "json")
	h.finds("lint policies/open.policy.hcl:2 file_unreadable", "lint policies/z.policy.hcl:1 name_not_snake_case")
	contains(t, h.out.String(), `"message": "a string is not closed"`)
	h.policy(0, "lint", "--exclude", "file_unreadable", "--exclude", "name_not_snake_case")
}

func TestPoliciesWithoutTestsOnlyWarnWhenTheyMay(t *testing.T) {
	h := policyHarness(t)
	change(t, "policies/deep/more.policy.hcl", pinned)
	for _, command := range []string{"test", "check"} {
		h.policy(3, command, "-o", "json")
		h.finds("test policies/deep no_tests")
		h.policy(0, command, "--allow-untested", "-o", "json")
		h.finds()
		h.says(
			"warning: policies/deep: there are no tests for these policies. Add a file ending .policytest.hcl in tests/deep.",
			"looked at 2 folders, 2 policies and 1 test file: no findings",
		)
	}
}

func TestAGapOnlyWarnsWhenItMayButAFailingTestDoesNot(t *testing.T) {
	h := policyHarness(t)
	change(t, policyTestFile, onlyGood)
	h.policy(0, "test", "--allow-untested")
	contains(t, h.said(), "warning: "+policyFile+":5: no test depends on the condition of 'pinned' failing. ")
	change(t, policyTestFile, terraformfake.Tests(terraformfake.Mock{Name: "versioned", Version: "null"}))
	h.policy(3, "test", "--allow-untested", "-o", "json")
	h.finds("test policies tests_fail")
	// What came of the tests, then what is wrong.
	contains(t, h.said(), "\n # modules.policytest.hcl... fail\nError: versioned is not as expected\nlooked at ")
}

func TestALinkedFolderIsNotFollowedAndTheLintSaysSo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making links needs privileges on Windows")
	}
	h := policyHarness(t)
	change(t, "shared/broken.policy.hcl", "{")
	if err := os.Symlink("../shared", "policies/common"); err != nil {
		t.Fatal(err)
	}
	const warning = "warning: policies/common is a link, which is not followed, so nothing in it is checked.\n"
	for command, warns := range map[string]bool{"lint": true, "check": true, "validate": false, "test": false, "fmt": false} {
		h.policy(0, command)
		if strings.Contains(h.said(), warning) != warns {
			t.Errorf("%s says %s", command, h.said())
		}
	}
}

func TestAFolderOfPoliciesAndOneOfTestsCanBeNamed(t *testing.T) {
	h := policyHarness(t)
	change(t, "elsewhere/a.policy.hcl", pinned)
	change(t, "checks/a.policytest.hcl", terraformfake.TestsOf(`"a.policy.hcl"`, terraformfake.Versioned, terraformfake.Unversioned))
	tools := h.has("terraform", "tfpolicy")
	h.policy(0, "check", "./elsewhere/", "--tests", "checks//", "--stage", "setup")
	judged := []string{}
	for _, call := range tools.Calls() {
		if strings.HasSuffix(call[0], "tfpolicy") {
			judged = append(judged, strings.Join(call[1:], " "))
		}
	}
	if judged[0] != "validate --policies=elsewhere --evaluation-stage=setup" || judged[1] != "test --policies=elsewhere --tests=checks --evaluation-stage=setup" {
		t.Error(judged)
	}
}

func TestInputsGoToTheTestsAndToNothingElse(t *testing.T) {
	h := policyHarness(t)
	change(t, "in.tfvars", "size = 1\n")
	tools := h.has("terraform", "tfpolicy")
	h.policy(0, "check", "--input", "a=1", "--input", "b=x=y", "--input-file", "in.tfvars")
	tests := 0
	for _, call := range tools.Calls() {
		given := strings.HasSuffix(strings.Join(call, " "), " --input=a=1 --input=b=x=y --input-file=in.tfvars")
		if given != (call[1] == "test") {
			t.Error(call)
		}
		if given {
			tests++
		}
	}
	if tests != 4 { // where they are, then in a copy: untouched, true and false
		t.Errorf("%d runs of the tests", tests)
	}
}

func TestPolicyFmtWritesTheFilesAndSaysWhichChanged(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, untidy)
	states := func() string { return strings.TrimSpace(filepath.ToSlash(h.out.String())) }
	h.policy(3, "fmt", "--check", "-o", "csv")
	if want := "FILE,STATE\n" + policyFile + ",not formatted\n" + policyTestFile + ",formatted"; states() != want {
		t.Error(states())
	}
	h.says("1 of 2 not formatted: run without --check")
	if readFile(t, policyFile) != untidy {
		t.Error("--check changes a file")
	}
	h.policy(0, "fmt", "-o", "json")
	var records []map[string]any
	if err := json.Unmarshal(h.out.Bytes(), &records); err != nil || len(records) != 2 || records[0]["state"] != "changed" || records[1]["state"] != "formatted" ||
		len(records[0]) != 2 || records[0]["file"] != filepath.FromSlash(policyFile) {
		t.Error(records, err)
	}
	h.says("changed 1 of 2; the rest were formatted")
	if readFile(t, policyFile) != pinned {
		t.Error("the file is not formatted")
	}
	h.has("tofu")
	h.policy(0, "fmt", "--check")
	h.says("0 of 2 not formatted")
}

func TestPolicyFmtStopsAtAFileTerraformCannotRead(t *testing.T) {
	h := policyHarness(t)
	change(t, policyFile, untidy)
	change(t, "policies/z.policy.hcl", "x "+terraformfake.Refused+" 1\n")
	for _, options := range [][]string{{"fmt"}, {"fmt", "--check"}} {
		h.policy(1, options...)
		contains(t, h.said(), "error: terraform fmt cannot read every file, so none is changed:\n", "policies/z.policy.hcl", "\nhint: ")
	}
	if readFile(t, policyFile) != untidy {
		t.Error("another file is changed")
	}
}

func TestAMissingPolicyToolIsOneErrorBeforeAnythingRuns(t *testing.T) {
	const noTfpolicy, noTerraform = "tfpolicy is not on PATH", "neither terraform nor tofu is on PATH"
	for _, test := range []struct{ command, present, message, hint string }{
		{"check", "terraform", noTfpolicy, terraform.TfpolicyHint},
		{"check", "tfpolicy", noTerraform, terraform.TerraformHint},
		{"check", "", noTerraform, terraform.TerraformHint},
		{"validate", "terraform", noTfpolicy, terraform.TfpolicyHint},
		{"test", "terraform", noTfpolicy, terraform.TfpolicyHint},
		{"fmt", "tfpolicy", noTerraform, terraform.TerraformHint},
	} {
		h := policyHarness(t)
		tools := h.has(test.present)
		h.policy(1, test.command)
		h.says("error: "+test.message, "hint: "+test.hint)
		if h.out.Len() != 0 || len(tools.Calls()) != 0 {
			t.Errorf("%s: %s %v", test.command, h.out, tools.Calls())
		}
	}
}

func TestPolicyLintNeedsNoTool(t *testing.T) {
	h := policyHarness(t)
	h.has()
	h.policy(0, "lint")
}

// toolRunner runs a tool as a test says.
type toolRunner func(ctx context.Context, request process.Request) (process.Result, error)

func (r toolRunner) Run(ctx context.Context, request process.Request) (process.Result, error) {
	return r(ctx, request)
}

func TestAPolicyToolThatCannotBeRunIsAnError(t *testing.T) {
	h := policyHarness(t)
	h.rt.Runner = toolRunner(func(context.Context, process.Request) (process.Result, error) {
		return process.Result{}, &os.PathError{Op: "fork/exec", Path: "/usr/bin/x", Err: os.ErrPermission}
	})
	for command, tool := range map[string]string{"check": "terraform", "validate": "tfpolicy", "test": "tfpolicy", "fmt": "terraform"} {
		h.policy(1, command)
		contains(t, h.said(), "error: "+tool+" could not be run: ", "hint: check that "+tool+" works by itself")
	}
}

func TestAPolicyCommandThatIsToldToStopRemovesItsCopiesFirst(t *testing.T) {
	signals(t)
	for _, command := range []string{"check", "test", "fmt"} {
		h := policyHarness(t)
		tools := h.has("terraform", "tfpolicy")
		folder := t.TempDir()
		t.Setenv("TMPDIR", folder)
		var told atomic.Bool
		h.rt.Runner = toolRunner(func(ctx context.Context, request process.Request) (process.Result, error) {
			if strings.Contains(strings.Join(request.Args, " "), folder) && !told.Swap(true) {
				if made, _ := os.ReadDir(folder); len(made) == 0 {
					t.Errorf("%s makes no copy", command)
				}
				raise(t, syscall.SIGTERM)
				ends(t, ctx)
			}
			return tools.Run(ctx, request)
		})
		h.policy(143, command)
		if left, err := os.ReadDir(folder); err != nil || len(left) != 0 || !told.Load() {
			t.Errorf("%s leaves %v behind: %v", command, left, err)
		}
		if h.out.Len() != 0 || h.err.Len() != 0 {
			t.Errorf("%s: %s %s", command, h.out, h.err)
		}
	}
}

func TestAPolicyCommandThatIsInterruptedRemovesItsCopiesFirst(t *testing.T) {
	h := policyHarness(t)
	tools := h.has("terraform", "tfpolicy")
	folder := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP"} { // the second is Windows'
		t.Setenv(name, folder)
	}
	ctx, interrupt := context.WithCancel(t.Context())
	h.rt.Context = ctx
	h.rt.Runner = toolRunner(func(ctx context.Context, request process.Request) (process.Result, error) {
		if strings.Contains(strings.Join(request.Args, " "), folder) {
			interrupt()
		}
		return tools.Run(ctx, request)
	})
	h.policy(ExitInterrupted, "test")
	h.says("error: interrupted")
	if left, err := os.ReadDir(folder); err != nil || len(left) != 0 {
		t.Errorf("%v is left behind: %v", left, err)
	}
}

func TestNoPoliciesToCheckIsAnError(t *testing.T) {
	h := policyHarness(t)
	for _, command := range []string{"check", "lint", "validate", "test", "fmt"} {
		h.policy(1, command, "nowhere")
		h.says("error: no such folder: nowhere", "hint: name the folder the policies are in")
		h.policy(1, command, "tests")
		h.says("error: No policies (files ending .policy.hcl) in tests or its subfolders",
			"hint: name the folder they are in; hidden and linked folders are passed over")
		if command == "validate" {
			continue
		}
		h.policy(1, command, "--tests", "nowhere")
		h.says("error: no such folder: nowhere", "hint: name the folder the tests are in, laid out as the policies")
	}
}

func TestAnInputFileForThePoliciesThatIsNotThereIsAnError(t *testing.T) {
	h := policyHarness(t)
	tools := h.has("terraform", "tfpolicy")
	for _, command := range []string{"check", "test"} {
		for path, want := range map[string]string{"none.tfvars": "no such file: none.tfvars", "policies": "not a file: policies", "": "not a file: ."} {
			h.policy(1, command, "--input-file", path)
			contains(t, h.said(), "error: "+want+"\nhint: name a file of values for the inputs")
		}
	}
	if len(tools.Calls()) != 0 {
		t.Error(tools.Calls())
	}
}

func TestABadPolicyOptionOrValueIsAUsageError(t *testing.T) {
	h := policyHarness(t)
	for _, test := range []struct {
		args  []string
		words string
	}{
		{[]string{"check", "--stage", "apply"}, "invalid value for --stage: 'apply' is not one of 'plan', 'setup'"},
		{[]string{"validate", "--stage", "PLAN"}, "'PLAN' is not one of 'plan', 'setup'"},
		{[]string{"test", "--stage", ""}, "'' is not one of 'plan', 'setup'"},
		{[]string{"lint", "--exclude", "nope"}, "invalid value for --exclude: Unknown rule: nope. The rules are enforce_missing"},
		{[]string{"check", "--exclude", "nope"}, "Unknown rule: nope"},
		{[]string{"test", "--input", "name"}, "invalid value for --input: give NAME=VALUE, not 'name'"},
		{[]string{"check", "--input", " =1"}, "give NAME=VALUE, not ' =1'"},
		{[]string{"validate", "--tests", "tests"}, "unknown flag: --tests"},
		{[]string{"lint", "--stage", "plan"}, "unknown flag: --stage"},
		{[]string{"fmt", "--exclude", "enforce_missing"}, "unknown flag: --exclude"},
		{[]string{"test", "--check"}, "unknown flag: --check"},
		{[]string{"check", "-p", "dev"}, "unknown shorthand flag: 'p'"},
		{[]string{"check", "-o", "xml"}, `"xml" is not one of`},
		{[]string{"check", "policies", "tests"}, "accepts at most 1 arg"},
	} {
		h.policy(2, test.args...)
		contains(t, usageError(h.err.String()), test.words)
	}
}

func TestAPolicyFolderNobodyMayOpenIsAUsageError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be read")
	}
	h := policyHarness(t)
	change(t, "shut/in.tfvars", "")
	if err := os.Chmod("shut", 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod("shut", 0o755) }()
	for option, args := range map[string][]string{"[FOLDER]": {"shut"}, "--tests": {"--tests", "shut"}, "--input-file": {"--input-file", "shut"}} {
		h.policy(2, append([]string{"check"}, args...)...)
		contains(t, h.said(), "invalid value for "+option+": path 'shut' is not readable.")
	}
}

func TestTheHelpOfPolicyLintNamesEveryRule(t *testing.T) {
	h := policyHarness(t)
	h.policy(0, "lint", "--help")
	for _, rule := range tfpolicy.Rules {
		contains(t, h.out.String(), "\n- "+rule.Name+": "+rule.Asks+"\n")
	}
}

// cutOff makes tfpolicy lose the provider registry in the copies of the folder cut_off, once
// it has judged the tests there as they are.
func (h *harness) cutOff() {
	tools := h.has("terraform", "tfpolicy")
	var copies atomic.Int32
	h.rt.Runner = toolRunner(func(ctx context.Context, request process.Request) (process.Result, error) {
		inCopy := request.Args[0] == "test" && strings.Contains(request.Args[1], "ldo-go-tfpolicy-") && filepath.Base(request.Args[1]) == "cut_off"
		if inCopy && copies.Add(1) > 1 {
			return process.Result{ExitCode: 1, Stdout: "Failure!\n", Stderr: "Error: no answer\n"}, nil
		}
		return tools.Run(ctx, request)
	})
}

func TestAFolderWhoseProofGoesWrongIsAnErrorAndTheRestIsChecked(t *testing.T) {
	const problem = "error: policies/cut_off: tfpolicy could not run the tests in a copy, so what they prove cannot be checked: Failure!\nError: no answer\nhint: "
	for _, command := range []string{"test", "check"} {
		h := policyHarness(t)
		change(t, "policies/cut_off/modules.policy.hcl", pinned)
		change(t, "tests/cut_off/modules.policytest.hcl", both)
		h.cutOff()
		h.policy(1, command, "-o", "json")
		h.finds()
		if !strings.HasPrefix(h.said(), "looked at 2 folders, 2 policies and 2 test files: no findings\n"+problem) {
			t.Error(h.said())
		}
		// Anything found in the other folder is there too, and is what the exit code says.
		change(t, policyTestFile, onlyGood)
		h.cutOff()
		h.policy(3, command, "-o", "json")
		h.finds("test " + policyFile + ":5 condition_can_be_true")
		contains(t, h.said(), problem)
		// That a test is missing may be let through, but not that nobody could look.
		h.cutOff()
		h.policy(1, command, "--allow-untested")
		contains(t, h.said(), problem)
		if errs.As(h.ended) != nil {
			t.Error("the error of one folder ends the whole run")
		}
	}
}

func TestAPageSaysWhatCouldNotBeChecked(t *testing.T) {
	h := policyHarness(t)
	change(t, "policies/cut_off/modules.policy.hcl", pinned)
	change(t, "tests/cut_off/modules.policytest.hcl", both)
	h.cutOff()
	h.policy(1, "test", "-o", "html")
	contains(t, filepath.ToSlash(h.out.String()), `<p class="note">looked at 2 folders`, `<p class="error">policies/cut_off: tfpolicy could not run`)
	h.has("tfpolicy")
	change(t, policyFile, notValid)
	h.policy(3, "validate", "-o", "html")
	contains(t, h.out.String(), "<p class=\"output\">Failure!\nError: modules.policy.hcl is not valid</p>")
}

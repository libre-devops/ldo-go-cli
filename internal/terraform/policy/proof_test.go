package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/terraformfake"
)

const (
	policyFile = "policies/modules.policy.hcl"
	testFile   = "tests/modules.policytest.hcl"
	// old is a filter that leaves out a version, which no policy without it would.
	old = `meta.version != "0.0.0"`
	// saysNothing is what the messages of the policies are in a copy.
	saysNothing = `"-"`
)

var (
	good = terraformfake.Versioned
	bad  = terraformfake.Unversioned
	// unrelated proves nothing: no policy looks at its module, and tfpolicy passes it.
	unrelated = terraformfake.Mock{Name: "other", Version: "null", Module: "example.test/other"}
	// leftOut is a module that old leaves out.
	leftOut = terraformfake.Mock{Name: "left_out", Version: `"0.0.0"`}
)

// judge runs the fake tfpolicy, and keeps the policies it was run on.
type judge struct {
	tool  *process.Command
	texts []string
	mu    sync.Mutex
	t     *testing.T
}

func newJudge(t *testing.T) *judge {
	return &judge{tool: tfpolicyTool(t, terraformfake.New("tfpolicy"), nil), t: t}
}

func (j *judge) run(policies, tests string) (process.Outcome, error) {
	data, err := os.ReadFile(filepath.Join(policies, "modules.policy.hcl"))
	if err != nil {
		return process.Outcome{}, err
	}
	j.mu.Lock()
	j.texts = append(j.texts, string(data))
	j.mu.Unlock()
	return j.tool.Attempt(j.t.Context(), "test", "--policies="+policies, "--tests="+tests)
}

// changedTo is the policies of the copies that had a change made, in no order.
func (j *judge) changedTo() []string {
	return slices.Sorted(slices.Values(j.texts[1:]))
}

// written puts a policy file and a test file of mocks in the current folder.
func written(t *testing.T, text string, mocks ...terraformfake.Mock) {
	t.Helper()
	temporary(t)
	here(t, map[string]string{policyFile: text, testFile: terraformfake.Tests(mocks...)})
}

func proved(t *testing.T, run runTests) (Report, error) {
	t.Helper()
	findings, err := prove(found(t, Policies, "").Folders[0], run)
	return Report{Findings: findings}, err
}

// unproved is what the tests in the current folder do not prove.
func unproved(t *testing.T) Report {
	t.Helper()
	report, err := proved(t, newJudge(t).run)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestTestsThatProveAPolicyLeaveNothingAndChangeNothing(t *testing.T) {
	written(t, pinned, good, bad)
	judge := newJudge(t)
	report, err := proved(t, judge.run)
	if err != nil || len(report.Findings) != 0 {
		t.Fatal(report, err)
	}
	same(t, text(t, policyFile), pinned)
	// Once untouched, then with the condition fixed to each value.
	same(t, judge.texts[0], terraformfake.Policy{Message: saysNothing}.Text())
	same(t, judge.changedTo(), []string{
		terraformfake.Policy{Condition: "false", Message: saysNothing}.Text(),
		terraformfake.Policy{Condition: "true", Message: saysNothing}.Text(),
	})
}

func TestWhatNoTestDependsOn(t *testing.T) {
	second := func(p terraformfake.Policy) string { p.Name = "second"; return p.Text() }
	for name, test := range map[string]struct {
		text  string
		mocks []terraformfake.Mock
		found []string
	}{
		"no test fails":         {pinned, []terraformfake.Mock{good}, []string{":5 condition_can_be_true"}},
		"no test passes":        {pinned, []terraformfake.Mock{bad}, []string{":5 condition_can_be_false"}},
		"no test of it at all":  {pinned, []terraformfake.Mock{unrelated}, []string{":5 condition_can_be_true", ":5 condition_can_be_false"}},
		"the filter untested":   {terraformfake.Policy{Filter: old}.Text(), []terraformfake.Mock{good, bad}, []string{":3 filter_can_be_true"}},
		"the filter tested":     {terraformfake.Policy{Condition: `meta.version == "5.2.0"`, Filter: old}.Text(), []terraformfake.Mock{good, bad, leftOut}, nil},
		"no condition":          {terraformfake.Policy{NoEnforce: true}.Text(), []terraformfake.Mock{good}, []string{":1 enforces_nothing"}},
		"another one's failure": {pinned + second(terraformfake.Policy{Condition: old}), []terraformfake.Mock{good, bad}, []string{":13 condition_can_be_true"}},
	} {
		t.Run(name, func(t *testing.T) {
			written(t, test.text, test.mocks...)
			want := []string{}
			for _, place := range test.found {
				want = append(want, policyFile+place)
			}
			report := unproved(t)
			same(t, rules(report), strings.Join(want, "\n"))
			for _, finding := range report.Findings {
				same(t, finding.Check, "test")
			}
		})
	}
}

func TestAnExpressionThatIsWrittenAsAPlainValue(t *testing.T) {
	type policy = terraformfake.Policy
	isTrue, isFalse := policy{Condition: "true"}, policy{Condition: "false"}
	always, never, any := ":5 condition_can_be_true", ":5 condition_can_be_false", ":3 filter_can_be_true"
	for _, test := range []struct {
		policy policy
		mocks  []terraformfake.Mock
		found  []string
		tried  []policy
	}{
		// It can never fail, which no test has to be run to find.
		{isTrue, []terraformfake.Mock{good}, []string{always}, []policy{isFalse}},
		{policy{Condition: "( (true) )"}, []terraformfake.Mock{good}, []string{always}, []policy{isFalse}},
		{policy{Condition: "true # until March"}, []terraformfake.Mock{good}, []string{always}, []policy{{Condition: "false # until March"}}},
		// A ban, with a test that shows it, then without one.
		{isFalse, []terraformfake.Mock{bad}, nil, []policy{isTrue}},
		{policy{Condition: "(false)"}, []terraformfake.Mock{bad}, nil, []policy{isTrue}},
		{isFalse, []terraformfake.Mock{unrelated}, []string{always}, []policy{isTrue}},
		{policy{Condition: "(/* never */ false)"}, []terraformfake.Mock{unrelated}, []string{always}, []policy{isTrue}},
		// It leaves nothing out, as a policy without a filter does.
		{policy{Filter: "true"}, []terraformfake.Mock{good, bad}, nil, []policy{{Filter: "true", Condition: "true"}, {Filter: "true", Condition: "false"}}},
		{policy{Filter: "(/* all */ true)"}, []terraformfake.Mock{good, bad}, nil,
			[]policy{{Filter: "(/* all */ true)", Condition: "true"}, {Filter: "(/* all */ true)", Condition: "false"}}},
		// It leaves everything out, which a test of what the policy judges would show.
		{policy{Filter: "false"}, []terraformfake.Mock{good}, []string{any, ":6" + always[2:], ":6" + never[2:]},
			[]policy{{Filter: "true"}, {Filter: "false", Condition: "true"}, {Filter: "false", Condition: "false"}}},
	} {
		t.Run(test.policy.Condition+test.policy.Filter, func(t *testing.T) {
			written(t, test.policy.Text(), test.mocks...)
			judge := newJudge(t)
			report, err := proved(t, judge.run)
			if err != nil {
				t.Fatal(err)
			}
			want, tried := []string{}, []string{}
			for _, place := range test.found {
				want = append(want, policyFile+place)
			}
			for _, copied := range test.tried {
				copied.Message = saysNothing
				tried = append(tried, copied.Text())
			}
			same(t, rules(report), strings.Join(want, "\n"))
			slices.Sort(tried)
			same(t, judge.changedTo(), tried)
		})
	}
}

func TestAFindingOfTheProofNamesThePolicyAndSaysWhatToDo(t *testing.T) {
	for text, want := range map[string]string{
		pinned: "no test depends on the condition of 'pinned' failing. Add one with expect_failure = true that breaks it and " +
			"nothing else, or give the policy a file and tests of its own if another always fails with it.",
		made("true"): "the condition of 'pinned' is always true, so it can never fail. Write what it has to check.",
		terraformfake.Policy{Filter: old}.Text(): "no test depends on the filter of 'pinned'. Add one it leaves out that would " +
			"fail without it.",
		terraformfake.Policy{NoEnforce: true}.Text(): "'pinned' enforces nothing, so there is nothing to prove. Give it an " +
			"enforce block.",
	} {
		written(t, text, good)
		same(t, unproved(t).Findings[0].Message, want)
	}
}

func TestFindingsAreInTheOrderOfTheFilesAndTheirText(t *testing.T) {
	many, want := "", []string{"policies/a.policy.hcl:1 enforces_nothing"}
	for number := range 12 {
		many += terraformfake.Policy{Name: fmt.Sprintf("p%d", number), Filter: old}.Text()
		at := func(line int, rule string) string { return fmt.Sprintf("%s:%d %s", policyFile, 9*number+line, rule) }
		want = append(want, at(3, "filter_can_be_true"), at(6, "condition_can_be_true"), at(6, "condition_can_be_false"))
	}
	written(t, many, unrelated)
	terraformfake.WritePolicies(t, ".", map[string]string{"policies/a.policy.hcl": terraformfake.Policy{NoEnforce: true}.Text()})
	same(t, rules(unproved(t)), lines(want...))
}

func TestAFilterWrittenAfterTheConditionIsFoundAfterIt(t *testing.T) {
	written(t, strings.TrimSuffix(pinned, "}\n")+"  filter = "+old+"\n}\n", unrelated)
	same(t, rules(unproved(t)), lines(
		policyFile+":5 condition_can_be_true", policyFile+":5 condition_can_be_false", policyFile+":8 filter_can_be_true",
	))
}

func TestAMessageThatReadsWhatAMockLeavesOutDoesNotHideAGap(t *testing.T) {
	// Fixed to false, the second policy fails the mock too, and its message has no owner to
	// name: an error, which would pass for a test that saw the policy fail.
	second := terraformfake.Policy{Name: "second", Condition: old, Message: `"Ask ${meta.owner}."`}
	written(t, pinned+second.Text(), bad)
	if report := unproved(t); !strings.Contains(rules(report), policyFile+":13 condition_can_be_false") {
		t.Error(rules(report))
	}
}

func TestTheMessagesOfACopySayNothingAndEveryLineStaysWhereItWas(t *testing.T) {
	const before = `module_policy "example.test/storage" "pinned" {
  enforce {
    condition     = meta.version != null
    error_message = join(" ", [ # why
      "Give the module",
      meta.version,
    ]) # who
    info_message  = <<-EOT
      Pinned.
    EOT
  }

  locals {
    error_message = "kept"
  }
}
`
	const after = `module_policy "example.test/storage" "pinned" {
  enforce {
    condition     = meta.version != null
    error_message = "-"


 # who
    info_message  = "-"


  }

  locals {
    error_message = "kept"
  }
}
`
	written(t, strings.ReplaceAll(before, "\n", "\r\n"), good, bad)
	judge := newJudge(t)
	if _, err := proved(t, judge.run); err != nil {
		t.Fatal(err)
	}
	same(t, strings.Split(strings.ReplaceAll(judge.texts[0], "\r\n", "\n"), "\n"), strings.Split(after, "\n"))
}

// filesIn is every file below folder, by its path from there, in name order.
func filesIn(t *testing.T, folder string) string {
	t.Helper()
	found := []string{}
	err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			below, _ := filepath.Rel(folder, path)
			found = append(found, filepath.ToSlash(below))
		}
		return err
	})
	if err != nil {
		t.Error(err)
	}
	return strings.Join(found, " ")
}

const plugins = `policy {
  plugins {
    beside  = { source = "../bin/tool" }
    missing = { source = "../bin/none" }
    apart   = { "source" : "registry.example.test/a/b" }
    unnamed = {}
  }
}
`

func TestTheCopyHoldsWhatTfpolicyReadsAsFarApartAsBefore(t *testing.T) {
	copies := temporary(t)
	module := here(t, map[string]string{
		policyFile:                  plugins + pinned,
		"policies/more.policy.json": "{}",
		"policies/README.md":        "",
		testFile:                    "policytest {\n  plugins {\n    own = { source = \"./own.sh\" }\n  }\n}\n" + terraformfake.Tests(good, bad),
		"tests/own.sh":              "#!/bin/sh\n",
		"bin/tool":                  "#!/bin/sh\n",
		"bin/other":                 "",
	})
	if err := os.Chmod("bin/tool", 0o555); err != nil {
		t.Fatal(err)
	}
	seen, mu, judge := []string{}, sync.Mutex{}, newJudge(t)
	report, err := proved(t, func(policies, tests string) (process.Outcome, error) {
		top := filepath.Dir(policies)
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, filesIn(t, top))
		if info, err := os.Stat(filepath.Join(top, "bin", "tool")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0o700 != 0o700 {
			t.Errorf("the plugin cannot be run and changed: %v %v", info, err)
		}
		// The whole path is there again, under the scratch folder.
		if below, _ := filepath.Rel(copies, top); !strings.HasSuffix(top, module[len(filepath.VolumeName(module)):]) || strings.HasPrefix(below, "..") {
			t.Error(top)
		}
		return judge.run(policies, tests)
	})
	if err != nil || len(report.Findings) != 0 {
		t.Fatal(report, err)
	}
	same(t, seen, slices.Repeat([]string{
		"bin/tool policies/modules.policy.hcl policies/more.policy.json tests/modules.policytest.hcl tests/own.sh",
	}, 3))
}

func TestAPolicyKeptReadOnlyIsChangedInTheCopy(t *testing.T) {
	written(t, pinned, good)
	if err := os.Chmod(policyFile, 0o444); err != nil {
		t.Fatal(err)
	}
	same(t, rules(unproved(t)), policyFile+":5 condition_can_be_true")
}

func TestALinkedFolderIsCopiedToWhereTheLinkIs(t *testing.T) {
	written(t, pinned, good)
	_ = os.Mkdir("module", 0o755)
	links(t, map[string]string{"module/policies": "../policies", "module/tests": "../tests"})
	judge := newJudge(t)
	findings, err := prove(found(t, "module/policies", "").Folders[0], judge.run)
	if err != nil {
		t.Fatal(err)
	}
	same(t, rules(Report{Findings: findings}), "module/policies/modules.policy.hcl:5 condition_can_be_true")
	same(t, len(judge.texts), 3)
}

func TestPluginsLeftRunningFromACopyAreStoppedAndNothingIsLookedForWithoutOne(t *testing.T) {
	copies := temporary(t)
	here(t, map[string]string{policyFile: pinned, testFile: terraformfake.Tests(good, bad)})
	list, end, mu := started, stop, sync.Mutex{}
	t.Cleanup(func() { started, stop = list, end })
	looked, stopped, running := 0, []int{}, map[int]string{}
	started = func() []program {
		mu.Lock()
		defer mu.Unlock()
		looked++
		found := []program{}
		for id, path := range running {
			found = append(found, program{id, path})
		}
		return found
	}
	stop = func(id int) {
		mu.Lock()
		defer mu.Unlock()
		stopped = append(stopped, id)
		delete(running, id)
	}
	unproved(t)
	same(t, looked, 0)
	terraformfake.WritePolicies(t, ".", map[string]string{
		policyFile: "policy {\n  plugins {\n    own = { source = \"./own\" }\n  }\n}\n" + pinned, "policies/own": "",
	})
	judge, runs := newJudge(t), 0
	if _, err := proved(t, func(policies, tests string) (process.Outcome, error) {
		mu.Lock()
		runs++
		running[runs] = filepath.Join(policies, "own")
		if !strings.HasPrefix(policies, copies) {
			t.Error(policies)
		}
		mu.Unlock()
		return judge.run(policies, tests)
	}); err != nil {
		t.Fatal(err)
	}
	slices.Sort(stopped)
	same(t, stopped, []int{1, 2, 3})
}

// answers gives each of outcomes in turn, the last of them from then on.
func answers(outcomes ...process.Outcome) runTests {
	var mu sync.Mutex
	return func(string, string) (process.Outcome, error) {
		mu.Lock()
		defer mu.Unlock()
		outcome := outcomes[0]
		if len(outcomes) > 1 {
			outcomes = outcomes[1:]
		}
		return outcome, nil
	}
}

func TestTestsThatFailInTheCopyProveNothing(t *testing.T) {
	written(t, pinned, good, bad)
	_, err := proved(t, answers(process.Outcome{Code: 1, Out: "a... fail", Err: "Error: no\n  settings.json"}))
	if !errs.Is(err, errs.Command) || errs.HintOf(err) == "" {
		t.Fatal(err)
	}
	same(t, err.Error(), "the tests pass where they are but not in a copy, so what they prove cannot be checked: "+
		"a... fail\nError: no\n  settings.json")
}

func TestARunThatJudgedNothingIsNotATestThatNoticed(t *testing.T) {
	for _, judged := range []string{"modules... pass", "   # module.example...\npass\n", "a...\u00a0pass"} {
		for _, changed := range []process.Outcome{
			{Code: 1, Out: "Failure!", Err: "Error: the registry did not answer"},
			// A word in what is said of an error is not a result.
			{Code: 1, Out: "Reading... done", Err: "Error: it said modules... fail"},
			{Code: 1, Out: "a... passed"},
			{Code: 127},
		} {
			written(t, pinned, good, bad)
			_, err := proved(t, answers(process.Outcome{Out: judged}, changed))
			if !errs.Is(err, errs.Command) || errs.HintOf(err) != "put right what it says, and run it again: it asks the provider registry each time" {
				t.Fatalf("%q, then %+v: %v", judged, changed, err)
			}
			same(t, err.Error(), "tfpolicy could not run the tests in a copy, so what they prove cannot be checked: "+changed.Text())
		}
	}
}

func TestResultsAreOnlyLookedForWhenTfpolicyListsThem(t *testing.T) {
	written(t, pinned, good, bad)
	if report, err := proved(t, answers(process.Outcome{Out: "all good"}, process.Outcome{Code: 1, Out: "not good"})); err != nil || len(report.Findings) != 0 {
		t.Error(report, err)
	}
}

func TestAPolicyFileThatCannotBeReadIsNeverPassedAsProved(t *testing.T) {
	written(t, "x = \"\n", good)
	_, err := proved(t, answers(process.Outcome{}))
	if !errs.Is(err, errs.Input) || lines(err.Error()) != "cannot read "+policyFile+": line 1: a string is not closed" || errs.HintOf(err) == "" {
		t.Error(err)
	}
}

func TestTheFirstOfTheErrorsIsGivenAndNoMoreIsStarted(t *testing.T) {
	var mu sync.Mutex
	count := 0
	err := eachAtOnce(1000, func(number int) error {
		mu.Lock()
		defer mu.Unlock()
		count++
		if number >= 5 {
			return fmt.Errorf("error %d", number)
		}
		return nil
	})
	if err == nil || err.Error() != "error 5" || count > 100 {
		t.Errorf("%v after %d", err, count)
	}
	if err := eachAtOnce(0, nil); err != nil {
		t.Error(err)
	}
}

package policy

import (
	"errors"
	"testing"
)

func TestAFindingSaysWhereItIs(t *testing.T) {
	same(t, Finding{Path: "policies/a.policy.hcl", Line: 3}.Place(), "policies/a.policy.hcl:3")
	same(t, Finding{Path: "policies"}.Place(), "policies")
}

func TestReportsAreJoinedInTheirOrder(t *testing.T) {
	first, second := Finding{Path: "a"}, Finding{Path: "b"}
	problem := errors.New("no answer")
	joined := Report{}
	joined.add()
	same(t, joined, Report{})
	joined.add(
		Report{Findings: []Finding{first}, Said: []string{"x"}, Warnings: []string{"left out"}},
		Report{},
		Report{Findings: []Finding{second}, Said: []string{"y"}, Errors: []error{problem}, Warnings: []string{"and this"}},
	)
	same(t, joined, Report{
		Findings: []Finding{first, second}, Said: []string{"x", "y"}, Errors: []error{problem}, Warnings: []string{"left out", "and this"},
	})
}

func TestTheNamesAreThoseThatScriptsLookFor(t *testing.T) {
	for rule, untested := range map[string]bool{
		NotFormatted: false, NotValid: false, TestsFail: false, TestsNeverRun: false,
		NoTests: true, ConditionCanBeTrue: true, ConditionCanBeFalse: true, FilterCanBeTrue: true, EnforcesNothing: true,
	} {
		if (Finding{Rule: rule}).Untested() != untested {
			t.Errorf("%s says that a policy is untested: want %v", rule, untested)
		}
	}
	same(t, []string{NotFormatted, NotValid, TestsFail, NoTests, TestsNeverRun, ConditionCanBeTrue, ConditionCanBeFalse,
		FilterCanBeTrue, EnforcesNothing, checkFmt, checkLint, checkValidate, checkTest},
		[]string{"not_formatted", "not_valid", "tests_fail", "no_tests", "tests_never_run", "condition_can_be_true",
			"condition_can_be_false", "filter_can_be_true", "enforces_nothing", "fmt", "lint", "validate", "test"})
}

package policy

import "strconv"

// The checks, in the order they run.
const (
	checkFmt      = "fmt"
	checkLint     = "lint"
	checkValidate = "validate"
	checkTest     = "test"
)

// What the checks find, apart from the rules of Lint.
const (
	NotFormatted        = "not_formatted"
	NotValid            = "not_valid"
	TestsFail           = "tests_fail"
	NoTests             = "no_tests"
	TestsNeverRun       = "tests_never_run"
	ConditionCanBeTrue  = "condition_can_be_true"
	ConditionCanBeFalse = "condition_can_be_false"
	FilterCanBeTrue     = "filter_can_be_true"
	EnforcesNothing     = "enforces_nothing"
)

// Finding is one thing found: the Check that found it, the Path of the file, or of the
// folder when it is about a whole folder, the Line (0 when it is about the whole of either),
// the Rule, a name to look it up or leave it out by, and the Message: what is wrong, and
// what to do.
type Finding struct {
	Check   string
	Path    string
	Line    int
	Rule    string
	Message string
}

// Place is where it is: the path, with :line after it when there is one.
func (f Finding) Place() string {
	if f.Line == 0 {
		return f.Path
	}
	return f.Path + ":" + strconv.Itoa(f.Line)
}

// Untested reports whether it says that a policy has no test, or none that would notice it
// going wrong.
func (f Finding) Untested() bool {
	switch f.Rule {
	case NoTests, ConditionCanBeTrue, ConditionCanBeFalse, FilterCanBeTrue, EnforcesNothing:
		return true
	}
	return false
}

// Report is what a check found.
type Report struct {
	Findings []Finding
	// Said is what the tool it ran said, each time it failed.
	Said []string
	// Errors are those of folders that could not be checked, while the others were.
	Errors []error
	// Warnings are about what was left out, none of which is a finding.
	Warnings []string
}

// add puts what other reports hold after what is here.
func (r *Report) add(others ...Report) {
	for _, other := range others {
		r.Findings = append(r.Findings, other.Findings...)
		r.Said = append(r.Said, other.Said...)
		r.Errors = append(r.Errors, other.Errors...)
		r.Warnings = append(r.Warnings, other.Warnings...)
	}
}

package policy

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/pathlib"
	"github.com/libre-devops/ldo-go-cli/internal/core/process"
)

// Whether a test would notice a policy going wrong.
//
// tfpolicy passes tests that prove nothing, such as one that expects a failure and gets it
// from another policy. So once the tests of a folder pass, each condition is fixed to true
// and then to false, and each filter to true, one at a time in a copy, and the tests have to
// fail each time. A change they pass is something no test depends on.

// copiesAtOnce is how many copies are tested at once: each run waits on the provider registry
// far longer than it works.
const copiesAtOnce = 8

var (
	// judged is what tfpolicy ends the line of a test it judged with. It may cut the line
	// after the dots.
	judged = regexp.MustCompile(`\.\.\.` + white + `+(pass|fail)\b`)
	// notWord is what a drive's name has that a folder's cannot.
	notWord = regexp.MustCompile(`\W`)
)

// runTests runs the tests in the folder tests on the policies in the folder policies.
type runTests func(policies, tests string) (process.Outcome, error)

// fix is a value an expression is fixed to, and what is wrong when no test fails for that: the
// rule, and the message, given the policy's name. An expression that is that value already is
// not tried: written is the message when that is wrong by itself, and empty when it is not.
type fix struct{ value, rule, message, written string }

var (
	conditionFixes = []fix{
		{
			value: "true", rule: ConditionCanBeTrue,
			message: "no test depends on the condition of '%s' failing. Add one with expect_failure = true that breaks " +
				"it and nothing else, or give the policy a file and tests of its own if another always fails with it.",
			written: "the condition of '%s' is always true, so it can never fail. Write what it has to check.",
		},
		// A condition written as false is a ban, which nothing has to meet.
		{
			value: "false", rule: ConditionCanBeFalse,
			message: "no test depends on the condition of '%s' passing. Add one that meets it.",
		},
	}
	// A filter written as true leaves nothing out, as a policy without one does.
	filterFixes = []fix{{
		value: "true", rule: FilterCanBeTrue,
		message: "no test depends on the filter of '%s'. Add one it leaves out that would fail without it.",
	}}
)

// change is a value in a policy file, and what is written in its place.
type change struct {
	value   Value
	written string
}

// doubt is what may be wrong with the tests: the finding it is if they still pass with the
// change made to its file. With no change, it is one already.
type doubt struct {
	finding Finding
	change  *change
}

// prove is what no test of folder depends on, in the order of its files and their text. Its
// tests have to have passed. An error when they do not pass in a copy too, or could not be
// run in one, as then a run that fails would prove nothing.
func prove(folder Folder, run runTests) ([]Finding, error) {
	var doubts []doubt
	for _, source := range folder.Policies {
		about, err := doubtsAbout(source)
		if err != nil {
			return nil, err
		}
		doubts = append(doubts, about...)
	}
	control, err := runCopy(folder, run, doubt{})
	if err != nil {
		return nil, err
	}
	if control.Code != 0 {
		return nil, errs.Commandf("the tests pass where they are but not in a copy, so what they prove cannot be checked: %s", control.Text()).
			WithHint("they may read a file that is neither a policy, a test nor a plugin")
	}
	listsResults := judged.MatchString(control.Out)
	unnoticed := make([]bool, len(doubts))
	err = eachAtOnce(len(doubts), func(number int) error {
		if doubts[number].change == nil {
			unnoticed[number] = true
			return nil
		}
		outcome, err := runCopy(folder, run, doubts[number])
		if err != nil {
			return err
		}
		if outcome.Code != 0 && listsResults && !judged.MatchString(outcome.Out) {
			return errs.Commandf("tfpolicy could not run the tests in a copy, so what they prove cannot be checked: %s", outcome.Text()).
				WithHint("put right what it says, and run it again: it asks the provider registry each time")
		}
		unnoticed[number] = outcome.Code == 0
		return nil
	})
	if err != nil {
		return nil, err
	}
	var findings []Finding
	for number, doubt := range doubts {
		if unnoticed[number] {
			findings = append(findings, doubt.finding)
		}
	}
	return findings, nil
}

// eachAtOnce does work for each number below count, several at a time, and gives the error of
// the lowest that failed. Once one has, no more are started.
func eachAtOnce(count int, work func(number int) error) error {
	failures := make([]error, count)
	queue := make(chan int)
	var failed atomic.Bool
	var group sync.WaitGroup
	for range min(copiesAtOnce, count) {
		group.Go(func() {
			for number := range queue {
				if failures[number] = work(number); failures[number] != nil {
					failed.Store(true)
				}
			}
		})
	}
	for number := 0; number < count && !failed.Load(); number++ {
		queue <- number
	}
	close(queue)
	group.Wait()
	for _, err := range failures {
		if err != nil {
			return err
		}
	}
	return nil
}

// doubtsAbout is every doubt about the tests of a policy file, in the order of its text.
func doubtsAbout(source *Source) ([]doubt, error) {
	if source.Err != nil {
		return nil, errs.Inputf("cannot read %s: %s", source.Path, source.Err).
			WithHint("what its tests prove cannot be checked until it can be read")
	}
	var doubts []doubt
	for _, policy := range source.Policies() {
		var fixed []expression
		for _, enforce := range policy.Of("enforce") {
			if condition, has := enforce.Get("condition"); has {
				fixed = append(fixed, expression{condition, conditionFixes})
			}
		}
		if len(fixed) == 0 {
			message := fmt.Sprintf("'%s' enforces nothing, so there is nothing to prove. Give it an enforce block.", policy.Name())
			doubts = append(doubts, doubt{finding: Finding{checkTest, source.Path, policy.Line, EnforcesNothing, message}})
		}
		if filter, has := policy.Get("filter"); has {
			fixed = append(fixed, expression{filter, filterFixes})
		}
		slices.SortStableFunc(fixed, func(a, b expression) int { return a.value.Start - b.value.Start })
		for _, each := range fixed {
			doubts = append(doubts, each.doubts(source.Path, policy.Name())...)
		}
	}
	return doubts, nil
}

// expression is one that a policy judges by, and what it is fixed to in the copies.
type expression struct {
	value Value
	fixes []fix
}

// doubts is those about the expression, in the policy called name in the file at path.
func (e expression) doubts(path, name string) []doubt {
	written := strings.Trim(e.value.Bare, "() \t\r\n") // brackets around the whole of it say nothing
	var found []doubt
	for _, fix := range e.fixes {
		message, made := fix.message, &change{e.value, fix.value}
		if written == fix.value {
			message, made = fix.written, nil
		}
		if message != "" {
			finding := Finding{checkTest, path, e.value.Line, fix.rule, fmt.Sprintf(message, name)}
			found = append(found, doubt{finding, made})
		}
	}
	return found
}

// runCopy runs the tests of folder in a copy of it, with the change of a doubt made. Each file
// is as far from the others as it was, for the paths that lead from one to another.
func runCopy(folder Folder, run runTests, tried doubt) (process.Outcome, error) {
	plugins := pluginsOf(folder)
	var outcome process.Outcome
	err := scratch(len(plugins) > 0, func(below string) error {
		for _, file := range slices.Concat(folder.Files, plugins) {
			if err := copyFile(file, place(below, file)); err != nil {
				return err
			}
		}
		for _, source := range folder.Policies {
			changes := silenced(source)
			if tried.change != nil && tried.finding.Path == source.Path {
				changes = append(changes, *tried.change)
			}
			if err := os.WriteFile(place(below, source.Path), []byte(changed(source.Text, changes)), 0o644); err != nil {
				return err
			}
		}
		var err error
		outcome, err = run(place(below, folder.Path), place(below, folder.TestsPath))
		return err
	})
	return outcome, err
}

// place is where the copy of a file or a folder goes: its full path again, under below.
func place(below, path string) string {
	full := absolute(path)
	drive := filepath.VolumeName(full)
	return filepath.Join(below, notWord.ReplaceAllString(drive, ""), full[len(drive):])
}

// copyFile makes a copy that can be run, if the file can, and changed and removed, even if it
// cannot.
func copyFile(path, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	from, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	info, err := from.Stat()
	if err != nil {
		return err
	}
	copied, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	_, err = io.Copy(copied, from)
	return errors.Join(err, copied.Close())
}

// pluginsOf is the plugins that the files of folder name by a path, which starts from the
// folder the file is in.
func pluginsOf(folder Folder) []string {
	var found []string
	for _, source := range slices.Concat(folder.Policies, folder.Tests) {
		for _, block := range source.Body.Of("policy", "policytest") {
			for _, plugins := range block.Of("plugins") {
				for _, plugin := range plugins.Attributes {
					named := filepath.FromSlash(plugin.Field("source"))
					file := filepath.Join(filepath.Dir(source.Path), named)
					if named != "" && !filepath.IsAbs(named) && pathlib.IsFile(file) {
						found = append(found, file)
					}
				}
			}
		}
	}
	return found
}

// silenced makes each message of the policies say nothing. One that reads what a mock leaves
// out is an error of its own, which would pass for a test that fails. It keeps its line ends,
// so that what tfpolicy says of a line stays true.
func silenced(source *Source) []change {
	var changes []change
	for _, block := range source.Body.AllBlocks() {
		if block.Type != "enforce" {
			continue
		}
		for _, name := range []string{"error_message", "info_message"} {
			if message, has := block.Get(name); has {
				changes = append(changes, change{message, `"-"` + strings.Repeat("\n", strings.Count(message.Text, "\n"))})
			}
		}
	}
	return changes
}

// changed is text with every change made, the last first, so that the places of the others
// stay right.
func changed(text string, changes []change) string {
	slices.SortFunc(changes, func(a, b change) int { return b.value.Start - a.value.Start })
	for _, change := range changes {
		text = text[:change.value.Start] + change.written + text[change.value.End:]
	}
	return text
}

package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
)

// What the commands that change something share: --write and --max-changes, the table of
// what changed or would, and what is said after it.
//
// A command reads what it was given, plans its changes and carries them out
// (core/changes), then hands the outcomes to reportChanges: a row for each change, a note
// of how many, and an exit of 3 when there is still something to change.

var changeResultColours = map[string]string{
	changes.ToChange: "yellow", changes.Changed: "green", changes.AsAsked: "green",
	changes.Failed: "red", changes.NotAttempted: "yellow",
}

const writeHelp = "Make the changes, rather than only say which."

// changeFlags are what every command that changes something takes.
type changeFlags struct {
	write bool
	limit int
}

// add gives cmd --max-changes and --write.
func (f *changeFlags) add(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.IntVar(&f.limit, "max-changes", changes.MaxChanges,
		"The most one run changes. With more than that to change, --write changes none.")
	flags.BoolVar(&f.write, "write", false, writeHelp)
}

// check is a usage error for a limit that allows nothing.
func (f *changeFlags) check() error {
	if f.limit < 1 {
		return Usagef("--max-changes", "%d is not in the range x>=1.", f.limit)
	}
	return nil
}

// changeReport says how a feature's outcomes are shown. What names one of the things
// changed (incident), Columns the two that say which it is (id and title), and Named gives
// those two of a plan.
//
// Waiting is a result of the feature's own for a change that was asked for and now waits
// on someone (an approver): how many is said, and the run ends as one with something still
// to change does. Shown gives, for a change by its field, how the table writes its values
// when that is not how the JSON has them (a duration, say). Called gives what a plan is
// called in a sentence, when the first of its two names alone does not say which it is.
type changeReport[P changes.Holder] struct {
	What    string
	Columns [2]string
	Named   func(P) (string, string)
	Limit   int
	Write   bool
	Stopped *errs.Error
	Waiting string
	Shown   map[string]func(any) string
	Called  func(P) string
}

// reportChanges shows what became of each plan, says how many changed or would, and ends
// as the run did: with the error that stopped the changes, once the table has shown how
// far they got, and with Attention when something is still to change, waits, or could not
// be changed.
func reportChanges[P changes.Holder](rt *Runtime, output render.Output, outcomes []changes.Outcome[P], report changeReport[P]) error {
	var rows [][]render.Cell
	records := []any{}
	for _, outcome := range outcomes {
		name, title := report.Named(outcome.Plan)
		rows = append(rows, changeRows(outcome.Plan.Planned(), outcome.Result, name, title, report.Shown)...)
		records = append(records, map[string]any{
			report.Columns[0]: name, report.Columns[1]: title, "result": outcome.Result,
			"changes": changeRecords(outcome.Plan.Planned()),
		})
	}
	headers := []string{strings.ToUpper(report.Columns[0]), strings.ToUpper(report.Columns[1]), "CHANGE", "FROM", "TO", "RESULT"}
	if err := rt.Console.Emit(output, headers, rows, records); err != nil {
		return err
	}
	attention := false
	waiting := 0
	var results []string
	for _, outcome := range outcomes {
		results = append(results, outcome.Result)
		problem := outcome.Plan.Planned().Problem
		if problem != "" {
			name, _ := report.Named(outcome.Plan)
			if report.Called != nil {
				name = report.Called(outcome.Plan)
			}
			rt.Console.Warn("%s %s was %s: left alone", report.What, name, problem)
		}
		// A plan whose problem is that it waits has been warned about already.
		if outcome.Result == report.Waiting && problem == "" {
			waiting++
		}
		attention = attention || outcome.Result == changes.ToChange || problem != ""
	}
	summariseChanges(rt, results, report.What, report.Limit, report.Write)
	if waiting > 0 {
		rt.Console.Note("%d %s(s) %s", waiting, report.What, report.Waiting)
	}
	if report.Stopped != nil {
		return report.Stopped
	}
	if attention || waiting > 0 {
		return Attention
	}
	return nil
}

// changeRows is a row for each thing that changes, or one saying nothing does.
func changeRows(planned changes.Plan, result, name, title string, shown map[string]func(any) string) [][]render.Cell {
	colour, known := changeResultColours[result]
	if !known {
		colour = "yellow"
	}
	said := render.Coloured(result, colour)
	if len(planned.Changes) == 0 {
		return [][]render.Cell{{render.Plain(name), render.Plain(title), render.Plain("-"), render.Plain("-"), render.Plain("-"), said}}
	}
	var rows [][]render.Cell
	for _, change := range planned.Changes {
		write := shown[change.Field]
		rows = append(rows, []render.Cell{render.Plain(name), render.Plain(title), render.Plain(change.Field),
			render.Plain(changeShown(change.Before, write)), render.Plain(changeShown(change.After, write)), said})
	}
	return rows
}

// changeRecords is a plan's changes as JSON has them: each value as it is.
func changeRecords(planned changes.Plan) []any {
	records := []any{}
	for _, change := range planned.Changes {
		records = append(records, map[string]any{"field": change.Field, "from": listed(change.Before), "to": listed(change.After)})
	}
	return records
}

// listed is a value as JSON holds it: a list with nothing in it is [], never null.
func listed(value any) any {
	if list, ok := value.([]string); ok && list == nil {
		return []string{}
	}
	return value
}

// changeShown is a value before or after a change, as a table shows it: by write when a
// field has its own way.
func changeShown(value any, write func(any) string) string {
	if value == nil {
		return "-"
	}
	if write != nil {
		return write(value)
	}
	if list, ok := value.([]string); ok {
		if len(list) == 0 {
			return "-"
		}
		return strings.Join(list, ", ")
	}
	return fmt.Sprint(value)
}

// summariseChanges says how many changed, or would, and what stands in the way.
func summariseChanges(rt *Runtime, results []string, what string, limit int, write bool) {
	count := func(wanted string) int {
		found := 0
		for _, result := range results {
			if result == wanted {
				found++
			}
		}
		return found
	}
	same := count(changes.AsAsked)
	if write {
		rt.Console.Note("changed %d %s(s); %d as asked already", count(changes.Changed), what, same)
		return
	}
	toChange := count(changes.ToChange)
	rt.Console.Note("%d %s(s) to change, %d as asked already (--write makes the changes)", toChange, what, same)
	if toChange > limit {
		rt.Console.Warn("that is more than one run changes (%d): --write would change none without a higher --max-changes", limit)
	}
}

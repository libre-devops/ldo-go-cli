package jsontext

import (
	"fmt"
	"sort"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The shared cases are the contract the Python ldo and LibreDevOpsHelpers meet too: each
// is checked as the Python's test_reading and test_expanding check it.
func TestSharedCases(t *testing.T) {
	for _, item := range sharedcases.Cases(t, "json") {
		t.Run(sharedcases.Name(item), func(t *testing.T) {
			switch kind := sharedcases.Text(item, "kind"); kind {
			case "read":
				sharedCaseReads(t, item)
			case "expand":
				sharedCaseExpands(t, item)
			default:
				t.Fatalf("a case of a kind this does not run: %q", kind)
			}
		})
	}
}

func sharedCaseReads(t *testing.T, item yamltext.Ordered) {
	text := sharedcases.Text(item, "text")
	if got, want := sharedOutcome(t, text, false), sharedExpected(t, item, "strict"); got != want {
		t.Errorf("strict:\ngot  %s\nwant %s", got, want)
	}
	if got, want := sharedOutcome(t, text, true), sharedExpected(t, item, "repaired"); got != want {
		t.Errorf("repaired:\ngot  %s\nwant %s", got, want)
	}
	listed, _ := item.Get("check")
	if got, want := sharedNotes(Check(text, nil)), sharedSplit(t, listed); got != want {
		t.Errorf("check:\ngot  %s\nwant %s", got, want)
	}
}

func sharedCaseExpands(t *testing.T, item yamltext.Ordered) {
	held, _ := item.Get("value")
	expanded, count := Expand(value.Normal(held))
	want, _ := item.Get("expanded")
	if sharedcases.Shape(expanded) != sharedcases.Shape(want) {
		t.Errorf("got %s, want %s", sharedcases.Shape(expanded), sharedcases.Shape(want))
	}
	wanted, _ := item.Get("count")
	if wantCount, _ := value.Int(wanted); count != wantCount {
		t.Errorf("unpacked %d, want %d", count, wantCount)
	}
}

// sharedOutcome is what reading text gives, as the cases compare it: the documents'
// shape and the notes, or the error's rules and whether they are all that is wrong, or
// that the text is empty.
func sharedOutcome(t *testing.T, text string, repair bool) string {
	parsed, err := Parse(text, repair)
	switch notJSON := AsNotJSON(err); {
	case notJSON != nil:
		return fmt.Sprintf("error: repairable %q, complete %v", notJSON.Repairable, notJSON.Complete)
	case errs.Is(err, errs.Input):
		return "error: empty"
	case err != nil:
		t.Fatalf("an error of no kind the cases know: %v", err)
	}
	return "documents " + sharedcases.Shape(parsed.Documents) + ", notes " + sharedNotes(parsed.Notes)
}

// sharedExpected is what the case says reading gives, written as sharedOutcome writes it.
func sharedExpected(t *testing.T, item yamltext.Ordered, key string) string {
	held, _ := item.Get(key)
	outcome, _ := held.(yamltext.Ordered)
	if problem, failed := outcome.Get("error"); failed {
		refused, _ := problem.(yamltext.Ordered)
		if empty, _ := refused.Get("empty"); empty == true {
			return "error: empty"
		}
		rules := []string{}
		listed, _ := refused.Get("repairable")
		for _, rule := range listed.([]any) {
			rules = append(rules, rule.(string))
		}
		complete, _ := refused.Get("complete")
		return fmt.Sprintf("error: repairable %q, complete %v", rules, complete)
	}
	documents, _ := outcome.Get("documents")
	notes, _ := outcome.Get("notes")
	return "documents " + sharedcases.Shape(documents) + ", notes " + sharedSplit(t, notes)
}

// sharedNotes is notes as the cases compare them: the not-json ones by line alone, since
// readers place them at different columns, and the rest in order.
func sharedNotes(notes []Note) string {
	lines := []int{}
	rest := []string{}
	for _, note := range notes {
		if note.Rule == "not-json" {
			lines = append(lines, note.Line)
			continue
		}
		rest = append(rest, fmt.Sprintf("%d:%d %s %s", note.Line, note.Column, note.Severity, note.Rule))
	}
	sort.Ints(lines)
	return fmt.Sprintf("not-json on lines %v, then %q", lines, rest)
}

// sharedSplit is a case's notes, each [line, column, severity, rule], written as
// sharedNotes writes them.
func sharedSplit(t *testing.T, listed any) string {
	rows, _ := listed.([]any)
	notes := make([]Note, 0, len(rows))
	for _, row := range rows {
		parts, _ := row.([]any)
		if len(parts) != 4 {
			t.Fatalf("a note of %d parts, not 4: %v", len(parts), row)
		}
		line, _ := value.Int(parts[0])
		column, _ := value.Int(parts[1]) // null for a not-json note, which is not compared
		severity, _ := parts[2].(string)
		rule, _ := parts[3].(string)
		notes = append(notes, Note{Line: line, Column: column, Severity: severity, Rule: rule})
	}
	return sharedNotes(notes)
}

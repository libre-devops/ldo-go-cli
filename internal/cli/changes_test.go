package cli

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/colour"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/render"
)

// thing is the least a plan can be: a name, a title, and what the shared plan holds.
type thing struct {
	changes.Plan
	name, title string
}

func thingOf(name string, planned ...changes.Change) thing {
	return thing{changes.Plan{Changes: planned}, name, "A thing"}
}

var (
	moved = thingOf("a", changes.Change{Field: "status", Before: "open", After: "closed"},
		changes.Change{Field: "tags", Before: []string{"x"}, After: []string{"x", "y"}})
	said = thingOf("b", changes.Change{Field: "comment", Before: nil, After: "Seen it"},
		changes.Change{Field: "tags", Before: []string{"x"}, After: []string(nil)})
	unmoved = thingOf("c")
	held    = thingOf("e", changes.Change{Field: "state", Before: "off", After: "on"},
		changes.Change{Field: "duration", Before: nil, After: "PT8H"})
)

func outcome(plan thing, result string) changes.Outcome[thing] {
	return changes.Outcome[thing]{Plan: plan, Result: result}
}

// reported is one report of outcomes: what it returned, and what it wrote.
type reported struct {
	err      error
	out, log string
}

// lines are the CSV's rows, without its header.
func (r reported) lines() []string {
	return strings.Split(strings.TrimSpace(r.out), "\n")[1:]
}

func reportThings(t *testing.T, output render.Output, outcomes []changes.Outcome[thing], report changeReport[thing]) reported {
	t.Helper()
	off := false
	colour.Use(&off)
	t.Cleanup(func() { colour.Use(nil) })
	out, log := &bytes.Buffer{}, &bytes.Buffer{}
	rt := &Runtime{Console: &render.Console{Out: out, Err: log}}
	report.What, report.Columns = "thing", [2]string{"name", "title"}
	report.Named = func(plan thing) (string, string) { return plan.name, plan.title }
	if report.Limit == 0 {
		report.Limit = changes.MaxChanges
	}
	err := reportChanges(rt, output, outcomes, report)
	return reported{err, out.String(), log.String()}
}

func TestARowForEachChangeAndOneForAThingWithNone(t *testing.T) {
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{
		outcome(moved, "to change"), outcome(said, "to change"), outcome(unmoved, "as asked already")}, changeReport[thing]{})
	if shown.err != Attention {
		t.Fatalf("ended with %v", shown.err)
	}
	want := []string{
		"NAME,TITLE,CHANGE,FROM,TO,RESULT",
		"a,A thing,status,open,closed,to change",
		`a,A thing,tags,x,"x, y",to change`,
		"b,A thing,comment,-,Seen it,to change",
		"b,A thing,tags,x,-,to change",
		"c,A thing,-,-,-,as asked already",
	}
	if got := strings.Split(strings.TrimSpace(shown.out), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s", shown.out)
	}
	contains(t, shown.log, "2 thing(s) to change, 1 as asked already (--write makes the changes)")
}

func TestJSONKeepsEachValueAsItIs(t *testing.T) {
	shown := reportThings(t, render.JSON, []changes.Outcome[thing]{outcome(said, "to change"), outcome(unmoved, "as asked already")}, changeReport[thing]{})
	var got any
	if err := json.Unmarshal([]byte(shown.out), &got); err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{"name": "b", "title": "A thing", "result": "to change", "changes": []any{
			map[string]any{"field": "comment", "from": nil, "to": "Seen it"},
			map[string]any{"field": "tags", "from": []any{"x"}, "to": []any{}},
		}},
		map[string]any{"name": "c", "title": "A thing", "result": "as asked already", "changes": []any{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%s", shown.out)
	}
}

func TestARunThatWroteEndsQuietlyAndSaysHowMany(t *testing.T) {
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(moved, "changed"), outcome(unmoved, "as asked already")}, changeReport[thing]{Write: true})
	if shown.err != nil {
		t.Fatalf("ended with %v", shown.err)
	}
	contains(t, shown.log, "changed 1 thing(s); 1 as asked already")
	if strings.Contains(shown.log, "--write") {
		t.Fatalf("said %s", shown.log)
	}
}

func TestNothingToChangeEndsQuietlyWithoutWriteToo(t *testing.T) {
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(unmoved, "as asked already")}, changeReport[thing]{})
	if shown.err != nil {
		t.Fatalf("ended with %v", shown.err)
	}
	contains(t, shown.log, "0 thing(s) to change, 1 as asked already")
}

func TestMoreToChangeThanOneRunChangesIsWarnedOf(t *testing.T) {
	several := []changes.Outcome[thing]{outcome(moved, "to change"), outcome(said, "to change")}
	contains(t, reportThings(t, render.CSV, several, changeReport[thing]{Limit: 1}).log,
		"that is more than one run changes (1): --write would change none without a higher --max-changes")
	if shown := reportThings(t, render.CSV, several, changeReport[thing]{Limit: 2}); strings.Contains(shown.log, "more than one run") {
		t.Fatalf("said %s", shown.log)
	}
	written := []changes.Outcome[thing]{outcome(moved, "changed"), outcome(said, "changed")}
	if shown := reportThings(t, render.CSV, written, changeReport[thing]{Limit: 1, Write: true}); strings.Contains(shown.log, "more than one run") {
		t.Fatalf("said %s", shown.log)
	}
}

func TestAThingThatCannotBeChangedIsSaidAndNeedsAttention(t *testing.T) {
	merged := thing{changes.Plan{Problem: "merged into 9"}, "d", "A thing"}
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(merged, "merged into 9"), outcome(moved, "changed")}, changeReport[thing]{Write: true})
	if shown.err != Attention {
		t.Fatalf("ended with %v", shown.err)
	}
	contains(t, shown.out, "d,A thing,-,-,-,merged into 9")
	contains(t, shown.log, "thing d was merged into 9: left alone")
}

func TestTheErrorThatStoppedTheChangesIsReturnedAfterTheTable(t *testing.T) {
	stopped := errs.APIf("no")
	stopped.Status = 403
	outcomes := []changes.Outcome[thing]{outcome(moved, "changed"), outcome(said, "failed"), outcome(unmoved, "not attempted")}
	shown := reportThings(t, render.CSV, outcomes, changeReport[thing]{Write: true, Stopped: stopped})
	if shown.err != error(stopped) {
		t.Fatalf("ended with %v", shown.err)
	}
	var results []string
	for _, line := range shown.lines() {
		results = append(results, line[strings.LastIndex(line, ",")+1:])
	}
	if want := []string{"changed", "changed", "failed", "failed", "not attempted"}; !reflect.DeepEqual(results, want) {
		t.Fatalf("results %q", results)
	}
	contains(t, shown.log, "changed 1 thing(s); 0 as asked already")
}

func TestATableShowsEachChangeBesideItsResult(t *testing.T) {
	shown := reportThings(t, render.Table, []changes.Outcome[thing]{outcome(moved, "to change")}, changeReport[thing]{})
	contains(t, shown.out, "NAME", "RESULT", "status", "open", "closed", "x, y", "to change")
}

func TestAChangeThatWaitsOnSomeoneIsCountedAndNeedsAttention(t *testing.T) {
	outcomes := []changes.Outcome[thing]{outcome(held, "waiting"), outcome(moved, "changed"), outcome(unmoved, "waiting")}
	shown := reportThings(t, render.CSV, outcomes, changeReport[thing]{Write: true, Waiting: "waiting"})
	if shown.err != Attention {
		t.Fatalf("ended with %v", shown.err)
	}
	contains(t, shown.out, "e,A thing,state,off,on,waiting")
	contains(t, shown.log, "changed 1 thing(s); 0 as asked already", "2 thing(s) waiting")
}

func TestAThingWhoseProblemIsThatItWaitsIsWarnedOfOnce(t *testing.T) {
	stuck := thing{changes.Plan{Problem: "waiting"}, "f", "A thing"}
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(stuck, "waiting")}, changeReport[thing]{Write: true, Waiting: "waiting"})
	if shown.err != Attention {
		t.Fatalf("ended with %v", shown.err)
	}
	contains(t, shown.log, "thing f was waiting: left alone")
	if strings.Contains(shown.log, "thing(s) waiting") {
		t.Fatalf("said %s", shown.log)
	}
}

func TestAResultOfAFeaturesOwnIsNothingSpecialUnlessItIsNamed(t *testing.T) {
	unnamed := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(held, "waiting")}, changeReport[thing]{Write: true})
	if unnamed.err != nil || strings.Contains(unnamed.log, "thing(s) waiting") {
		t.Fatalf("ended with %v, said %s", unnamed.err, unnamed.log)
	}
	none := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(moved, "changed")}, changeReport[thing]{Write: true, Waiting: "waiting"})
	if none.err != nil || strings.Contains(none.log, "thing(s) waiting") {
		t.Fatalf("ended with %v, said %s", none.err, none.log)
	}
}

func TestTheErrorThatStoppedTheChangesComesBeforeWhatWaits(t *testing.T) {
	stopped := errs.APIf("no")
	outcomes := []changes.Outcome[thing]{outcome(held, "waiting"), outcome(moved, "failed")}
	shown := reportThings(t, render.CSV, outcomes, changeReport[thing]{Write: true, Stopped: stopped, Waiting: "waiting"})
	if shown.err != error(stopped) {
		t.Fatalf("ended with %v", shown.err)
	}
	contains(t, shown.log, "1 thing(s) waiting")
}

func TestAFieldCanBeShownItsOwnWayInATableAndKeptAsItIsInJSON(t *testing.T) {
	hours := map[string]func(any) string{"duration": func(value any) string {
		return strings.ToLower(strings.TrimPrefix(value.(string), "PT"))
	}}
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(held, "to change")}, changeReport[thing]{Shown: hours})
	if want := []string{"e,A thing,state,off,on,to change", "e,A thing,duration,-,8h,to change"}; !reflect.DeepEqual(shown.lines(), want) {
		t.Fatalf("got\n%s", shown.out)
	}
	written := reportThings(t, render.JSON, []changes.Outcome[thing]{outcome(held, "to change")}, changeReport[thing]{Shown: hours})
	var got []map[string]any
	if err := json.Unmarshal([]byte(written.out), &got); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"field": "state", "from": "off", "to": "on"}, map[string]any{"field": "duration", "from": nil, "to": "PT8H"}}
	if !reflect.DeepEqual(got[0]["changes"], want) {
		t.Fatalf("got\n%s", written.out)
	}
}

func TestAPlanCanBeCalledSomethingFullerThanItsFirstName(t *testing.T) {
	merged := thing{changes.Plan{Problem: "merged into 9"}, "d", "Disk full"}
	shown := reportThings(t, render.CSV, []changes.Outcome[thing]{outcome(merged, "merged into 9")},
		changeReport[thing]{Called: func(plan thing) string { return plan.name + " of many" }})
	contains(t, shown.log, "thing d of many was merged into 9: left alone")
	contains(t, shown.out, "d,Disk full,-,-,-,merged into 9")
}

func TestAResultIsColouredByWhatItSays(t *testing.T) {
	for result, want := range map[string]string{"changed": "green", "as asked already": "green", "failed": "red",
		"to change": "yellow", "not attempted": "yellow", "merged into 9": "yellow"} {
		rows := changeRows(changes.Plan{}, result, "a", "A thing", nil)
		if got := rows[0][5]; got.Text != result || got.Colour != want {
			t.Errorf("%s is %+v", result, got)
		}
	}
}

func TestTheChangeFlagsDefaultToADryRunOfTwentyAtMost(t *testing.T) {
	var flags changeFlags
	cmd := &cobra.Command{Use: "x"}
	flags.add(cmd)
	if err := cmd.ParseFlags(nil); err != nil {
		t.Fatal(err)
	}
	if flags.write || flags.limit != 20 || flags.check() != nil {
		t.Fatalf("%+v", flags)
	}
	if err := cmd.ParseFlags([]string{"--write", "--max-changes", "0"}); err != nil {
		t.Fatal(err)
	}
	if !flags.write {
		t.Fatal("--write was not taken")
	}
	if got := usageError(flags.check().Error()); got != "invalid value for --max-changes: 0 is not in the range x>=1." {
		t.Fatalf("said %q", got)
	}
}

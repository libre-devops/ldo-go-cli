package incidents

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/value"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/graphfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/sharedcases"
)

// The cases the Python ldo, LibreDevOpsHelpers (Set-LdoDefenderIncident) and ldo-go share
// (incident-changes.json). The file holds what each case and each run is given, and what
// the Python package makes of it: the same must be made of it here.

const sharedChanges = "incident-changes"

// What a case and a run are given. The rest of each is what is made of that.
var (
	caseGiven = []string{"name", "incident", "asked"}
	runGiven  = []string{"name", "incidents", "asked", "write", "limit", "refuse"}
)

// held is what a shared case holds under key, or nothing.
func held(found yamltext.Ordered, key string) any {
	item, _ := found.Get(key)
	return item
}

// sharedRuns are the runs in the shared file.
func sharedRuns(t *testing.T) []yamltext.Ordered {
	t.Helper()
	var runs []yamltext.Ordered
	for _, item := range held(sharedcases.File(t, sharedChanges), "runs").([]any) {
		runs = append(runs, item.(yamltext.Ordered))
	}
	if len(runs) == 0 {
		t.Fatal("the shared file has no runs")
	}
	return runs
}

// sharedRecord is the shared file's base incident with what differs of it, as Graph would
// return it.
func sharedRecord(t *testing.T, differs any) map[string]any {
	t.Helper()
	record := map[string]any{}
	for _, part := range []any{held(sharedcases.File(t, sharedChanges), "base"), differs} {
		encoded, err := json.Marshal(part)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(encoded, &record); err != nil {
			t.Fatal(err)
		}
	}
	return record
}

// askedOf is what a shared case asks, as the package takes it.
func askedOf(t *testing.T, given any) Asked {
	t.Helper()
	var asked Asked
	for _, pair := range given.(yamltext.Ordered) {
		text, _ := pair.Value.(string)
		var tags []string
		if list, isList := pair.Value.([]any); isList {
			for _, tag := range list {
				tags = append(tags, tag.(string))
			}
		}
		switch pair.Key {
		case "assigned_to":
			asked.AssignedTo = &text
		case "status":
			asked.Status = &text
		case "classification":
			asked.Classification = &text
		case "determination":
			asked.Determination = &text
		case "resolving_comment":
			asked.ResolvingComment = &text
		case "comment":
			asked.Comment = &text
		case "add_tags":
			asked.AddTags = tags
		case "remove_tags":
			asked.RemoveTags = tags
		default:
			t.Fatalf("a case asks for %s, which is nothing known here", pair.Key)
		}
	}
	return asked
}

// refused is an error and its hint, as the shared file writes them.
func refused(err error) yamltext.Ordered {
	return yamltext.Ordered{{Key: "error", Value: err.Error()}, {Key: "hint", Value: orNil(errs.HintOf(err))}}
}

// plannedOf is what the package makes of a case: the plan, or the error and its hint.
func plannedOf(t *testing.T, shared yamltext.Ordered) yamltext.Ordered {
	t.Helper()
	made, err := PlanFor(IncidentFrom(sharedRecord(t, held(shared, "incident"))), askedOf(t, held(shared, "asked")))
	if errs.Is(err, errs.Input) {
		return refused(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	shown := []any{}
	for _, change := range made.Changes {
		shown = append(shown, yamltext.Ordered{{Key: "field", Value: change.Field}, {Key: "from", Value: change.Before},
			{Key: "to", Value: change.After}})
	}
	return yamltext.Ordered{{Key: "changes", Value: shown}, {Key: "body", Value: made.Body},
		{Key: "comment", Value: orNil(made.Comment)}, {Key: "problem", Value: made.Problem}}
}

// sentTo is the changes a queue was asked for, as the shared file writes them.
func sentTo(t *testing.T, queue *graphfake.IncidentQueue) []any {
	t.Helper()
	sent := []any{}
	for _, change := range queue.Sent() {
		body, err := yamltext.Decode([]byte(change.Body), true)
		if err != nil {
			t.Fatalf("%s to %s was sent %q: %v", change.Method, change.ID, change.Body, err)
		}
		sent = append(sent, yamltext.Ordered{{Key: "method", Value: change.Method}, {Key: "id", Value: change.ID}, {Key: "body", Value: body}})
	}
	return sent
}

// ranOf is what the package makes of a run: each incident's result, what was sent, and
// whether a failure stopped it; or the error and its hint.
func ranOf(t *testing.T, run yamltext.Ordered) yamltext.Ordered {
	t.Helper()
	var records []map[string]any
	for _, differs := range held(run, "incidents").([]any) {
		records = append(records, sharedRecord(t, differs))
	}
	queue := graphfake.NewIncidentQueue(t, records...)
	if listed, ok := held(run, "refuse").([]any); ok {
		for _, id := range listed {
			queue.Refuse[id.(string)] = httpfake.GraphError(403, "Forbidden", "no")
		}
	}
	graph, _ := client(t, queue.Handler)
	asked := askedOf(t, held(run, "asked"))
	var made []Plan
	for _, record := range records {
		incident, err := graph.Incident(context.Background(), record["id"].(string), false)
		if err != nil {
			t.Fatal(err)
		}
		made = append(made, planned(t, incident, asked))
	}
	limit := changes.MaxChanges
	if given, ok := value.Int(held(run, "limit")); ok {
		limit = given
	}
	outcomes, stopped, err := CarryOut(context.Background(), graph, made, held(run, "write").(bool), limit)
	if errs.Is(err, errs.Input) {
		return append(refused(err), yamltext.Pair{Key: "sent", Value: sentTo(t, queue)})
	}
	if err != nil {
		t.Fatal(err)
	}
	results := []any{}
	for _, outcome := range outcomes {
		results = append(results, yamltext.Ordered{{Key: "id", Value: outcome.Plan.Incident.ID}, {Key: "result", Value: outcome.Result}})
	}
	return yamltext.Ordered{{Key: "results", Value: results}, {Key: "sent", Value: sentTo(t, queue)}, {Key: "stopped", Value: stopped != nil}}
}

// expected is a case or a run without what it was given: what is to be made of it.
func expected(shared yamltext.Ordered, given []string) yamltext.Ordered {
	var rest yamltext.Ordered
	for _, pair := range shared {
		if !slices.Contains(given, pair.Key) {
			rest = append(rest, pair)
		}
	}
	return rest
}

func TestACaseIsPlannedAsTheSharedCasesSay(t *testing.T) {
	for _, shared := range sharedcases.Cases(t, sharedChanges) {
		t.Run(sharedcases.Name(shared), func(t *testing.T) {
			// The order a body's properties are written in is part of its shape.
			made, want := sharedcases.Shape(plannedOf(t, shared)), sharedcases.Shape(expected(shared, caseGiven))
			if made != want {
				t.Fatalf("made\n%s\nwant\n%s", made, want)
			}
		})
	}
}

func TestARunGoesAsTheSharedCasesSay(t *testing.T) {
	for _, run := range sharedRuns(t) {
		t.Run(sharedcases.Name(run), func(t *testing.T) {
			made, want := sharedcases.Shape(ranOf(t, run)), sharedcases.Shape(expected(run, runGiven))
			if made != want {
				t.Fatalf("made\n%s\nwant\n%s", made, want)
			}
		})
	}
}

func TestTheSharedFileHoldsTheLimitTheStatusesAndTheDeterminationsOfThePackage(t *testing.T) {
	file := sharedcases.File(t, sharedChanges)
	if limit, ok := value.Int(held(file, "limit")); !ok || limit != changes.MaxChanges {
		t.Errorf("the limit is %v, and %d here", held(file, "limit"), changes.MaxChanges)
	}
	statuses := make([]string, len(GivenStatuses))
	for index, given := range GivenStatuses {
		statuses[index] = given.Graph
	}
	if made, want := sharedcases.Shape(statuses), sharedcases.Shape(held(file, "statuses")); made != want {
		t.Errorf("the statuses are\n%s\nand here\n%s", want, made)
	}
	listed := held(file, "determinations").(yamltext.Ordered)
	if len(listed) != len(Determinations) {
		t.Errorf("%d classifications have determinations, and %d here", len(listed), len(Determinations))
	}
	for _, pair := range listed {
		if made, want := sharedcases.Shape(Determinations[pair.Key]), sharedcases.Shape(pair.Value); made != want {
			t.Errorf("%s takes\n%s\nand here\n%s", pair.Key, want, made)
		}
	}
}

// kindsOf is the keys of what is made of each case or run, as "error hint".
func kindsOf(shared []yamltext.Ordered, given []string) []string {
	var kinds []string
	for _, one := range shared {
		keys := expected(one, given).Keys()
		sort.Strings(keys)
		kinds = append(kinds, strings.Join(keys, " "))
	}
	return kinds
}

func TestEachSortOfCaseAndRunIsAmongTheSharedCases(t *testing.T) {
	cases, runs := sharedcases.Cases(t, sharedChanges), sharedRuns(t)
	for _, kind := range []string{"body changes comment problem", "error hint"} {
		if !slices.Contains(kindsOf(cases, caseGiven), kind) {
			t.Errorf("no case makes %s", kind)
		}
	}
	for _, key := range []string{"problem", "comment"} {
		if !slices.ContainsFunc(cases, func(shared yamltext.Ordered) bool { return sharedcases.Text(shared, key) != "" }) {
			t.Errorf("no case has a %s", key)
		}
	}
	for _, kind := range []string{"results sent stopped", "error hint sent"} {
		if !slices.Contains(kindsOf(runs, runGiven), kind) {
			t.Errorf("no run makes %s", kind)
		}
	}
	if !slices.ContainsFunc(runs, func(run yamltext.Ordered) bool { return held(run, "stopped") == true }) {
		t.Error("no run is stopped by a failure")
	}
	results := map[string]bool{}
	for _, run := range runs {
		listed, _ := held(run, "results").([]any)
		for _, result := range listed {
			results[sharedcases.Text(result.(yamltext.Ordered), "result")] = true
		}
	}
	for _, result := range []string{changes.ToChange, changes.Changed, changes.AsAsked, changes.Failed, changes.NotAttempted} {
		if !results[result] {
			t.Errorf("no run ends with an incident %s (%v)", result, slices.Sorted(maps.Keys(results)))
		}
	}
}

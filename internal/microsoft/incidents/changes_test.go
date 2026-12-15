package incidents

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/graphfake"
)

// props are the properties of an incident that differ from a new one's.
type props = map[string]any

// anIncident is incident number as Graph returns one nobody has worked on, with what
// differs of it.
func anIncident(number int, differs props) Incident {
	return IncidentFrom(graphfake.NewIncident(number, differs))
}

// planned is what asked would change about incident: asking must not be refused.
func planned(t *testing.T, incident Incident, asked Asked) Plan {
	t.Helper()
	made, err := PlanFor(incident, asked)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

// bodyOf is a plan's body as it would be sent: {} when there is nothing to send.
func bodyOf(t *testing.T, made Plan) string {
	t.Helper()
	if len(made.Body) == 0 {
		return "{}"
	}
	encoded, err := json.Marshal(made.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// changesOf is a plan's changes, to compare: none is an empty list.
func changesOf(made Plan) []changes.Change {
	return append([]changes.Change{}, made.Changes...)
}

func sameChanges(t *testing.T, made Plan, want ...changes.Change) {
	t.Helper()
	if got := changesOf(made); !reflect.DeepEqual(got, append([]changes.Change{}, want...)) {
		t.Fatalf("changes %#v, want %#v", got, want)
	}
}

// refusal is the Input error err has to be, saying said.
func refusal(t *testing.T, err error, said string) *errs.Error {
	t.Helper()
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), said) {
		t.Fatalf("error %v, want an input error saying %q", err, said)
	}
	return errs.As(err)
}

// recorder is a client that notes the plans it is given, and fails on the incidents it is
// told to.
type recorder struct {
	failing []string
	made    []string
}

func (r *recorder) Change(_ context.Context, given Plan) error {
	if slices.Contains(r.failing, given.Incident.ID) {
		failure := errs.APIf("no")
		failure.Status = 500
		return failure
	}
	r.made = append(r.made, given.Incident.ID)
	return nil
}

func TestAGraphValueIsTypedWithHyphens(t *testing.T) {
	if got := Typed("notEnoughDataToValidate"); got != "not-enough-data-to-validate" {
		t.Error(got)
	}
	if got := Typed("malware"); got != "malware" {
		t.Error(got)
	}
}

func TestAStatusIsNamedAsPeopleTypeIt(t *testing.T) {
	if status, err := StatusNamed(" In-Progress "); err != nil || status != "inProgress" {
		t.Errorf("%q %v", status, err)
	}
	if status, err := StatusNamed("resolved"); err != nil || status != "resolved" {
		t.Errorf("%q %v", status, err)
	}
	_, err := StatusNamed("redirected")
	if hint := refusal(t, err, "unknown status 'redirected'").Hint; hint != "use one of active, in-progress, resolved" {
		t.Errorf("hint %q", hint)
	}
}

// A name is lowered as the Python ldo lowers it: a dotted capital I is not a plain i, so
// neither tool takes "act\u0130ve" for active.
func TestANameIsLoweredAsThePythonLowersIt(t *testing.T) {
	_, err := StatusNamed("act\u0130ve")
	refusal(t, err, "unknown status")
	_, _, err = Classified("true-pos\u0130tive", new("malware"))
	refusal(t, err, "unknown classification")
	_, _, err = Classified("true-positive", new("phish\u0130ng"))
	refusal(t, err, "is not a determination of true-positive")
	if status, err := StatusNamed("ACTIVE"); err != nil || status != "active" {
		t.Errorf("%q %v", status, err)
	}
}

func TestEveryDeterminationOfAClassificationIsTakenByItsTypedName(t *testing.T) {
	for typed, graph := range map[string]string{"true-positive": "truePositive", "informational": "informationalExpectedActivity",
		"false-positive": "falsePositive"} {
		for _, determination := range Determinations[graph] {
			classification, found, err := Classified(typed, new(Typed(determination)))
			if err != nil || classification != graph || found != determination {
				t.Errorf("%s as %s is %q and %q: %v", Typed(determination), typed, classification, found, err)
			}
		}
	}
}

func TestTheDeterminationsAreThoseThePortalOffers(t *testing.T) {
	want := map[string][]string{
		"truePositive": {"multiStagedAttack", "maliciousUserActivity", "compromisedAccount", "malware", "phishing",
			"unwantedSoftware", "other"},
		"informationalExpectedActivity": {"securityTesting", "lineOfBusinessApplication", "confirmedActivity", "other"},
		"falsePositive":                 {"notMalicious", "notEnoughDataToValidate", "other"},
	}
	if !reflect.DeepEqual(Determinations, want) {
		t.Errorf("%v", Determinations)
	}
}

func TestAClassificationIsReadWhateverItsCaseAndSpacing(t *testing.T) {
	classification, determination, err := Classified(" True-Positive ", new(" Malware "))
	if err != nil || classification != "truePositive" || determination != "malware" {
		t.Errorf("%q %q %v", classification, determination, err)
	}
}

func TestNotSetTakesAClassificationAwayAndTakesNoDetermination(t *testing.T) {
	classification, determination, err := Classified("not-set", nil)
	if err != nil || classification != "unknown" || determination != "unknown" {
		t.Errorf("%q %q %v", classification, determination, err)
	}
	_, _, err = Classified("not-set", new("other"))
	refusal(t, err, "not-set takes no determination")
}

func TestAClassificationThatIsNotOneNamesThoseThatAre(t *testing.T) {
	_, _, err := Classified("benign", new("other"))
	hint := refusal(t, err, "unknown classification 'benign'").Hint
	if hint != "use one of true-positive, informational, false-positive, not-set" {
		t.Errorf("hint %q", hint)
	}
}

func TestAClassificationNeedsADeterminationOfItsOwn(t *testing.T) {
	_, _, err := Classified("false-positive", nil)
	hint := refusal(t, err, "needs its determination").Hint
	if hint != "false-positive takes one of not-malicious, not-enough-data-to-validate, other" {
		t.Errorf("hint %q", hint)
	}
	_, _, err = Classified("false-positive", new("malware"))
	refusal(t, err, "'malware' is not a determination of false-positive")
}

func TestAskingForNothingIsRefused(t *testing.T) {
	_, err := Check(Asked{})
	refusal(t, err, "nothing to change")
}

func TestWhatIsAskedIsTrimmed(t *testing.T) {
	asked := Asked{
		AssignedTo: new(" ana@corp.example "), Status: new("resolved"), ResolvingComment: new(" a test \n"),
		AddTags: []string{" pci ", "pci", "vip"}, RemoveTags: []string{" old "}, Comment: new(" seen it "),
	}
	want := Asked{
		AssignedTo: new("ana@corp.example"), Status: new("resolved"), ResolvingComment: new("a test"),
		AddTags: []string{"pci", "vip"}, RemoveTags: []string{"old"}, Comment: new("seen it"),
	}
	cleaned, err := Check(asked)
	if err != nil || !reflect.DeepEqual(cleaned, want) {
		t.Errorf("%+v %v", cleaned, err)
	}
}

func TestWhatCannotBeAskedIsRefusedBeforeAnythingIsRead(t *testing.T) {
	for name, test := range map[string]struct {
		asked Asked
		said  string
	}{
		"owner of two lines":           {Asked{AssignedTo: new("ana\nbob")}, "an owner is one line of text"},
		"empty comment":                {Asked{Comment: new("  ")}, "a comment cannot be empty"},
		"empty reason":                 {Asked{Status: new("resolved"), ResolvingComment: new("")}, "resolved cannot be empty"},
		"empty tag":                    {Asked{AddTags: []string{" "}}, "a tag cannot be empty"},
		"tag with a tab":               {Asked{RemoveTags: []string{"a\tb"}}, "a tag is one line of text"},
		"redirected":                   {Asked{Status: new("redirected")}, "cannot be given the status 'redirected'"},
		"awaiting action":              {Asked{Status: new("awaitingAction")}, "cannot be given the status 'awaitingAction'"},
		"determination alone":          {Asked{Determination: new("malware")}, "a determination needs its classification"},
		"unknown classification":       {Asked{Classification: new("benign"), Determination: new("other")}, "unknown classification"},
		"classification alone":         {Asked{Classification: new("truePositive")}, "truePositive needs its determination"},
		"determination of another":     {Asked{Classification: new("falsePositive"), Determination: new("malware")}, "'malware' is not a determination of falsePositive"},
		"not set with a determination": {Asked{Classification: new("unknown"), Determination: new("other")}, "an incident with no classification has no determination"},
		"reason while active":          {Asked{Status: new("active"), ResolvingComment: new("done")}, "only an incident being resolved"},
		"reason alone":                 {Asked{ResolvingComment: new("done")}, "only an incident being resolved"},
		"tag both ways":                {Asked{AddTags: []string{"pci", "vip"}, RemoveTags: []string{"vip"}}, "a tag cannot be both added and removed: vip"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Check(test.asked)
			refusal(t, err, test.said)
			_, err = PlanFor(anIncident(1, nil), test.asked)
			refusal(t, err, test.said)
		})
	}
}

func TestAnOwnerIsGivenToAnIncidentWithoutThatOwner(t *testing.T) {
	made := planned(t, anIncident(1, nil), Asked{AssignedTo: new("ana@corp.example")})
	sameChanges(t, made, changes.Change{Field: "assigned_to", Before: nil, After: "ana@corp.example"})
	if body := bodyOf(t, made); body != `{"assignedTo":"ana@corp.example"}` || made.Comment != "" || made.Problem != "" {
		t.Errorf("body %s, comment %q, problem %q", body, made.Comment, made.Problem)
	}
}

func TestAnIncidentWithThatOwnerAlreadyIsLeftAloneWhateverTheCase(t *testing.T) {
	owned := anIncident(1, props{"assignedTo": "Ana@Corp.Example"})
	made := planned(t, owned, Asked{AssignedTo: new("ana@corp.example")})
	sameChanges(t, made)
	if body := bodyOf(t, made); body != "{}" {
		t.Errorf("body %s", body)
	}
}

func TestAnOwnerIsTakenAwayOnlyWhereThereIsOne(t *testing.T) {
	owned := planned(t, anIncident(1, props{"assignedTo": "ana@corp.example"}), Asked{AssignedTo: new("")})
	sameChanges(t, owned, changes.Change{Field: "assigned_to", Before: "ana@corp.example", After: nil})
	if body := bodyOf(t, owned); body != `{"assignedTo":null}` {
		t.Errorf("body %s", body)
	}
	sameChanges(t, planned(t, anIncident(1, nil), Asked{AssignedTo: new("")}))
}

func TestAStatusChangesOnlyWhenItDiffers(t *testing.T) {
	made := planned(t, anIncident(1, nil), Asked{Status: new("inProgress")})
	sameChanges(t, made, changes.Change{Field: "status", Before: "active", After: "inProgress"})
	if body := bodyOf(t, made); body != `{"status":"inProgress"}` {
		t.Errorf("body %s", body)
	}
	if body := bodyOf(t, planned(t, anIncident(1, props{"status": "inProgress"}), Asked{Status: new("inProgress")})); body != "{}" {
		t.Errorf("body %s", body)
	}
}

func TestAClassificationAndItsDeterminationAreSentTogether(t *testing.T) {
	asked := Asked{Classification: new("truePositive"), Determination: new("phishing")}
	both := `{"classification":"truePositive","determination":"phishing"}`
	fresh := planned(t, anIncident(1, nil), asked)
	sameChanges(t, fresh, changes.Change{Field: "classification", Before: "unknown", After: "truePositive"},
		changes.Change{Field: "determination", Before: "unknown", After: "phishing"})
	if body := bodyOf(t, fresh); body != both {
		t.Errorf("body %s", body)
	}
	half := planned(t, anIncident(1, props{"classification": "truePositive", "determination": "malware"}), asked)
	sameChanges(t, half, changes.Change{Field: "determination", Before: "malware", After: "phishing"})
	if body := bodyOf(t, half); body != both {
		t.Errorf("body %s", body)
	}
	same := planned(t, anIncident(1, props{"classification": "truePositive", "determination": "phishing"}), asked)
	sameChanges(t, same)
	if body := bodyOf(t, same); body != "{}" {
		t.Errorf("body %s", body)
	}
}

func TestAClassificationIsTakenAwayWithItsDetermination(t *testing.T) {
	classified := anIncident(1, props{"classification": "falsePositive", "determination": "other"})
	if body := bodyOf(t, planned(t, classified, Asked{Classification: new("unknown")})); body != `{"classification":"unknown","determination":"unknown"}` {
		t.Errorf("body %s", body)
	}
	if body := bodyOf(t, planned(t, anIncident(1, nil), Asked{Classification: new("unknown")})); body != "{}" {
		t.Errorf("body %s", body)
	}
	// An incident Graph gives no classification at all is one that has none.
	bare := anIncident(1, props{"classification": nil, "determination": nil})
	if body := bodyOf(t, planned(t, bare, Asked{Classification: new("unknown")})); body != "{}" {
		t.Errorf("body %s", body)
	}
}

func TestClosingSetsTheStatusWhatItWasAndWhy(t *testing.T) {
	asked := Asked{Status: new("resolved"), Classification: new("informationalExpectedActivity"),
		Determination: new("securityTesting"), ResolvingComment: new("the red team, as planned")}
	made := planned(t, anIncident(1, nil), asked)
	want := `{"status":"resolved","classification":"informationalExpectedActivity","determination":"securityTesting",` +
		`"resolvingComment":"the red team, as planned"}`
	if body := bodyOf(t, made); body != want {
		t.Errorf("body %s", body)
	}
	var fields []string
	for _, change := range made.Changes {
		fields = append(fields, change.Field)
	}
	if !slices.Equal(fields, []string{"status", "classification", "determination", "resolving_comment"}) {
		t.Errorf("changes %v", fields)
	}
	closed := anIncident(1, props{"status": "resolved", "classification": "informationalExpectedActivity",
		"determination": "securityTesting", "resolvingComment": " the red team, as planned "})
	sameChanges(t, planned(t, closed, asked))
	another := planned(t, closed, Asked{Status: new("resolved"), ResolvingComment: new("a drill")})
	sameChanges(t, another, changes.Change{Field: "resolving_comment", Before: "the red team, as planned", After: "a drill"})
	if body := bodyOf(t, another); body != `{"resolvingComment":"a drill"}` {
		t.Errorf("body %s", body)
	}
}

func TestTagsAreAddedAndRemovedFromThosePeopleGave(t *testing.T) {
	tagged := anIncident(1, props{"customTags": []any{"pci", "old"}, "systemTags": []any{"Ransomware"}})
	made := planned(t, tagged, Asked{AddTags: []string{"vip", "pci"}, RemoveTags: []string{"old", "gone"}})
	sameChanges(t, made, changes.Change{Field: "tags", Before: []string{"pci", "old"}, After: []string{"pci", "vip"}})
	if body := bodyOf(t, made); body != `{"customTags":["pci","vip"]}` {
		t.Errorf("body %s", body)
	}
}

func TestTagsAlreadyAsAskedAreLeftAloneAndATagIsMatchedAsWritten(t *testing.T) {
	tagged := anIncident(1, props{"customTags": []any{"pci"}, "systemTags": []any{"Ransomware"}})
	if body := bodyOf(t, planned(t, tagged, Asked{AddTags: []string{"pci"}, RemoveTags: []string{"vip"}})); body != "{}" {
		t.Errorf("body %s", body)
	}
	// Defender's own tags are not ones to remove.
	if body := bodyOf(t, planned(t, tagged, Asked{RemoveTags: []string{"Ransomware"}})); body != "{}" {
		t.Errorf("body %s", body)
	}
	if body := bodyOf(t, planned(t, tagged, Asked{AddTags: []string{"PCI"}})); body != `{"customTags":["pci","PCI"]}` {
		t.Errorf("body %s", body)
	}
}

// The last tag taken away is sent as an empty list: null would not be one.
func TestTheLastTagTakenAwayIsSentAsAnEmptyList(t *testing.T) {
	made := planned(t, anIncident(1, props{"customTags": []any{"old"}}), Asked{RemoveTags: []string{"old"}})
	sameChanges(t, made, changes.Change{Field: "tags", Before: []string{"old"}, After: []string{}})
	if body := bodyOf(t, made); body != `{"customTags":[]}` {
		t.Errorf("body %s", body)
	}
}

func TestACommentIsAddedUnlessItWasSaidAlready(t *testing.T) {
	made := planned(t, anIncident(1, nil), Asked{Comment: new("seen it")})
	sameChanges(t, made, changes.Change{Field: "comment", Before: nil, After: "seen it"})
	if body := bodyOf(t, made); body != "{}" || made.Comment != "seen it" {
		t.Errorf("body %s, comment %q", body, made.Comment)
	}
	said := anIncident(1, props{"comments": []any{props{"comment": " seen it\n"}, "not a comment", props{"comment": nil}}})
	again := planned(t, said, Asked{Comment: new("seen it")})
	sameChanges(t, again)
	if again.Comment != "" {
		t.Errorf("comment %q", again.Comment)
	}
	if comment := planned(t, said, Asked{Comment: new("seen it twice")}).Comment; comment != "seen it twice" {
		t.Errorf("comment %q", comment)
	}
}

func TestAnIncidentMergedIntoAnotherIsNotChanged(t *testing.T) {
	merged := anIncident(1, props{"status": "redirected", "redirectIncidentId": "7"})
	made := planned(t, merged, Asked{AssignedTo: new("ana@corp.example"), Comment: new("mine")})
	sameChanges(t, made)
	if body := bodyOf(t, made); body != "{}" || made.Comment != "" || made.Problem != "merged into 7" {
		t.Errorf("body %s, comment %q, problem %q", body, made.Comment, made.Problem)
	}
	unnamed := planned(t, anIncident(1, props{"status": "redirected"}), Asked{Comment: new("mine")})
	if unnamed.Problem != "merged into another incident" {
		t.Errorf("problem %q", unnamed.Problem)
	}
}

// What is trimmed is what the Python ldo's str.strip trims: the information separators
// too, which Go's own trimming leaves.
func TestTextIsTrimmedAsThePythonTrimsIt(t *testing.T) {
	cleaned, err := Check(Asked{AssignedTo: new("\x1f ana@corp.example\u2003\x1c"), Comment: new("\u00a0seen it\x1d")})
	if err != nil || *cleaned.AssignedTo != "ana@corp.example" || *cleaned.Comment != "seen it" {
		t.Errorf("%+v %v", cleaned, err)
	}
	if !Blank(" \x1f\t") || Blank(" a ") || !Blank("") {
		t.Error("blank")
	}
	_, err = Check(Asked{AssignedTo: new("ana\x7fbob")})
	refusal(t, err, "an owner is one line of text")
}

// plans is what asked would change about each of incidents.
func plans(t *testing.T, asked Asked, incidents ...Incident) []Plan {
	t.Helper()
	made := make([]Plan, len(incidents))
	for index, one := range incidents {
		made[index] = planned(t, one, asked)
	}
	return made
}

// results is what became of each plan, in order.
func results(outcomes []Outcome) []string {
	found := make([]string, len(outcomes))
	for index, outcome := range outcomes {
		found[index] = outcome.Result
	}
	return found
}

func TestNothingIsChangedWithoutWrite(t *testing.T) {
	client := &recorder{}
	asked := Asked{Status: new("inProgress")}
	outcomes, stopped, err := CarryOut(context.Background(), client,
		plans(t, asked, anIncident(1, nil), anIncident(2, props{"status": "inProgress"})), false, changes.MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	if got := results(outcomes); !slices.Equal(got, []string{"to change", "as asked already"}) {
		t.Errorf("results %v", got)
	}
	if outcomes[0].Plan.Incident.ID != "1" || outcomes[1].Plan.Incident.ID != "2" {
		t.Errorf("outcomes %+v", outcomes)
	}
	if len(client.made) != 0 || stopped != nil {
		t.Errorf("made %v, stopped %v", client.made, stopped)
	}
}

func TestWriteChangesOnlyWhatDiffers(t *testing.T) {
	client := &recorder{}
	asked := Asked{Status: new("inProgress")}
	merged := anIncident(3, props{"status": "redirected", "redirectIncidentId": "9"})
	outcomes, stopped, err := CarryOut(context.Background(), client,
		plans(t, asked, anIncident(1, nil), anIncident(2, props{"status": "inProgress"}), merged), true, changes.MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	if got := results(outcomes); !slices.Equal(got, []string{"changed", "as asked already", "merged into 9"}) {
		t.Errorf("results %v", got)
	}
	if !slices.Equal(client.made, []string{"1"}) || stopped != nil {
		t.Errorf("made %v, stopped %v", client.made, stopped)
	}
}

func TestMoreChangesThanTheLimitAreRefusedBeforeAnyIsMade(t *testing.T) {
	client := &recorder{}
	asked := Asked{Status: new("inProgress")}
	three := plans(t, asked, anIncident(1, nil), anIncident(2, nil), anIncident(3, props{"status": "inProgress"}))
	_, _, err := CarryOut(context.Background(), client, three, true, 1)
	hint := refusal(t, err, "2 incidents would change, and the most").Hint
	if hint != "run it without writing to see them, then raise the limit" || len(client.made) != 0 {
		t.Errorf("hint %q, made %v", hint, client.made)
	}
	// Those already as asked do not count, and a dry run only says.
	outcomes, _, err := CarryOut(context.Background(), client, three, true, 2)
	if got := results(outcomes); err != nil || !slices.Equal(got, []string{"changed", "changed", "as asked already"}) {
		t.Errorf("results %v, error %v", got, err)
	}
	dry, _, err := CarryOut(context.Background(), &recorder{}, three, false, 1)
	if got := results(dry); err != nil || !slices.Equal(got, []string{"to change", "to change", "as asked already"}) {
		t.Errorf("results %v, error %v", got, err)
	}
}

func TestTheLimitIsTwentyUnlessTold(t *testing.T) {
	if changes.MaxChanges != 20 {
		t.Fatalf("the limit is %d", changes.MaxChanges)
	}
	var numbered []Incident
	for number := 1; number < 22; number++ {
		numbered = append(numbered, anIncident(number, nil))
	}
	many := plans(t, Asked{Status: new("inProgress")}, numbered...)
	_, _, err := CarryOut(context.Background(), &recorder{}, many, true, changes.MaxChanges)
	refusal(t, err, "21 incidents would change")
	outcomes, _, err := CarryOut(context.Background(), &recorder{}, many[:20], true, changes.MaxChanges)
	if err != nil || len(outcomes) != 20 {
		t.Fatalf("%d outcomes, error %v", len(outcomes), err)
	}
	for _, result := range results(outcomes) {
		if result != "changed" {
			t.Errorf("result %q", result)
		}
	}
}

func TestAFailureStopsTheChangesAndSaysWhatWasNotAttempted(t *testing.T) {
	client := &recorder{failing: []string{"2"}}
	asked := Asked{Status: new("inProgress")}
	four := plans(t, asked, anIncident(1, nil), anIncident(2, nil), anIncident(3, nil), anIncident(4, props{"status": "inProgress"}))
	outcomes, stopped, err := CarryOut(context.Background(), client, four, true, changes.MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	if got := results(outcomes); !slices.Equal(got, []string{"changed", "failed", "not attempted", "as asked already"}) {
		t.Errorf("results %v", got)
	}
	if !slices.Equal(client.made, []string{"1"}) {
		t.Errorf("made %v", client.made)
	}
	if stopped == nil || stopped.Kind != errs.API || stopped.Status != 500 {
		t.Errorf("stopped %+v", stopped)
	}
}

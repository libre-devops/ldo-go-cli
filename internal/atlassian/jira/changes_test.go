package jira

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/atlassianfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

var (
	benBrown = PersonFrom(atlassianfake.Ben)
	start    = Transition{ID: "11", Name: "Start", To: "In Progress"}
	resolve  = Transition{ID: "31", Name: "Resolve", To: "Done"}
	wontDo   = Transition{ID: "32", Name: "Won't do", To: "Done"}
	reopen   = Transition{ID: "41", Name: "Reopen", To: "To Do", Needs: []string{"Reason", "Severity"}}
)

// given is text that was given, as Asked holds it: nil is what was not.
func given(value string) *string { return &value }

// theIssue is OPS-1 as the fake has it: to do, and Ana's.
func theIssue() Issue { return anIssue("OPS-1", "To Do", true) }

func anIssue(key, status string, assigned bool) Issue {
	return IssueFrom(atlassianfake.IssueRecord(key, "Patch "+key, status, status, assigned), atlassianfake.Site, "")
}

// person is someone still here, with no email shown.
func person(account, name string) Person { return Person{AccountID: account, Name: name, Active: true} }

func people(found ...atlassianfake.Object) []Person {
	var read []Person
	for _, one := range found {
		read = append(read, PersonFrom(one))
	}
	return read
}

// asked is what was asked of the site since the first of its requests that is counted
// from, each without its address or its query.
func asked(transport *httpfake.Transport, from int) []string {
	found := []string{}
	for _, seen := range transport.Seen()[from:] {
		found = append(found, strings.TrimPrefix(seen.URL.Path, "/rest/api/3"))
	}
	return found
}

// sent is each change the site was asked for, as one line.
func sent(site *atlassianfake.Fake) []string {
	found := []string{}
	for _, change := range site.Sent {
		found = append(found, change.String())
	}
	return found
}

func change(method, path string, body any) string {
	return atlassianfake.Change{Method: method, Path: path, Body: body}.String()
}

func equal[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}

// unchanged fails unless planned is a plan to change nothing about issue.
func unchanged(t *testing.T, planned Plan, err error, issue Issue) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned, Plan{Issue: issue})
}

// refused fails unless err is one of this tool's errors of the kind, saying message.
func refused(t *testing.T, err error, kind errs.Kind, message string) *errs.Error {
	t.Helper()
	found := errs.As(err)
	if found == nil || found.Kind != kind || found.Message != message {
		t.Fatalf("error %v, want %s: %s", err, kind, message)
	}
	return found
}

func results(outcomes []Outcome) []string {
	var found []string
	for _, outcome := range outcomes {
		found = append(found, outcome.Result)
	}
	return found
}

// What is asked ---------------------------------------------------------------------------

func TestWhatCannotBeAskedIsRefusedBeforeAnythingIsRead(t *testing.T) {
	cases := []struct {
		name    string
		asked   Asked
		problem string
	}{
		{"nothing", Asked{}, "nothing to change"},
		{"me and another", Asked{Assignee: given("ben"), Me: true}, "an issue goes to one person: you, or the one named"},
		{"a transition alone", Asked{Via: given("Resolve")}, "a transition is named only with the status it leads to"},
		{"two lines of a name", Asked{Assignee: given("ben\nbrown")}, "an assignee is one line of text"},
		{"no status", Asked{Status: given(" ")}, "a status cannot be empty"},
		{"a status with a control character", Asked{Status: given("Done\x00")}, "a status is one line of text"},
		{"no transition", Asked{Status: given("Done"), Via: given("")}, "a transition cannot be empty"},
		{"no label", Asked{AddLabels: []string{""}}, "a label cannot be empty"},
		{"a label of two words", Asked{AddLabels: []string{"needs review"}}, "a label has no spaces in it: 'needs review'"},
		{"a label with a tab", Asked{RemoveLabels: []string{"a\tb"}}, "a label is one line of text"},
		{"a label too long", Asked{AddLabels: []string{strings.Repeat("x", 256)}}, "a label is 255 characters at most"},
		{"a label both ways", Asked{AddLabels: []string{"vip", " vip", "pci"}, RemoveLabels: []string{"vip", "vip"}},
			"a label cannot be both added and removed: vip"},
		{"no comment", Asked{Comment: given(" \n ")}, "a comment cannot be empty"},
		{"a comment with a control character", Asked{Comment: given("Seen\x07 it")}, "a comment is text: it cannot hold control characters"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Check(tc.asked)
			refused(t, err, errs.Input, tc.problem)
			if _, err := PlanFor(theIssue(), tc.asked, Known{}); !errs.Is(err, errs.Input) {
				t.Fatalf("planned all the same: %v", err)
			}
		})
	}
}

func TestWhatIsAskedIsTrimmedAndEachLabelKeptOnce(t *testing.T) {
	cleaned, err := Check(Asked{
		Assignee:     given("  ben "),
		Status:       given(" Done "),
		Via:          given(" Resolve\t"),
		AddLabels:    []string{" vip", "vip", "PCI"},
		RemoveLabels: []string{"old "},
		Comment:      given("\n  Patched tonight. \n\n Rebooted\tat 02:00 \n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, cleaned, Asked{
		Assignee:     given("ben"),
		Status:       given("Done"),
		Via:          given("Resolve"),
		AddLabels:    []string{"vip", "PCI"},
		RemoveLabels: []string{"old"},
		Comment:      given("Patched tonight.\nRebooted\tat 02:00"),
	})
	longest, err := Check(Asked{AddLabels: []string{strings.Repeat("x", 255)}})
	if err != nil || len(longest.AddLabels[0]) != 255 {
		t.Fatalf("%v, error %v", longest.AddLabels, err)
	}
	nobody, err := Check(Asked{Assignee: given("  ")})
	if err != nil || nobody.Assignee == nil || *nobody.Assignee != "" {
		t.Fatalf("%v, error %v", nobody.Assignee, err)
	}
}

// A label's length is counted in characters, as the Python counts it, and the white
// space around a name is what Python's strip takes for it.
func TestALabelIsMeasuredInCharactersAndTextTrimmedAsPythonTrimsIt(t *testing.T) {
	accented, err := Check(Asked{AddLabels: []string{strings.Repeat("é", 255)}})
	if err != nil || len(accented.AddLabels) != 1 {
		t.Fatalf("%v, error %v", accented.AddLabels, err)
	}
	_, err = Check(Asked{AddLabels: []string{strings.Repeat("é", 256)}})
	refused(t, err, errs.Input, "a label is 255 characters at most")
	cleaned, err := Check(Asked{Assignee: given("\x1f ben\x1c"), AddLabels: []string{"\x1dvip "}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, cleaned, Asked{Assignee: given("ben"), AddLabels: []string{"vip"}})
	_, err = Check(Asked{AddLabels: []string{"needs review"}})
	refused(t, err, errs.Input, `a label has no spaces in it: 'needs\xa0review'`)
}

// Who has it ------------------------------------------------------------------------------

func TestAnIssueGoesToThePersonFoundByTheirAccount(t *testing.T) {
	planned, err := PlanFor(theIssue(), Asked{Assignee: given("ben")}, Known{Assignee: &benBrown})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Changes, []changes.Change{{Field: "assignee", Before: "Ana", After: "Ben Brown"}})
	equal(t, planned.Steps, []Step{{"assignee", httpx.Object{"accountId": "acc2"}}})
	if planned.Problem != "" {
		t.Fatalf("problem %q", planned.Problem)
	}
}

func TestAnIssueSomeoneHasAlreadyIsLeftAlone(t *testing.T) {
	ana := PersonFrom(atlassianfake.Ana)
	planned, err := PlanFor(theIssue(), Asked{Assignee: given("ANA")}, Known{Assignee: &ana})
	unchanged(t, planned, err, theIssue())
	// Another account by the same name is another person.
	namesake := person("acc9", "Ana")
	again, err := PlanFor(theIssue(), Asked{Assignee: given("ana")}, Known{Assignee: &namesake})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, again.Changes, []changes.Change{{Field: "assignee", Before: "Ana", After: "Ana"}})
	equal(t, again.Steps, []Step{{"assignee", httpx.Object{"accountId": "acc9"}}})
}

func TestAnIssueGoesToMeOrToNobody(t *testing.T) {
	free := anIssue("OPS-1", "To Do", false)
	ana := PersonFrom(atlassianfake.Ana)
	mine, err := PlanFor(free, Asked{Me: true}, Known{Assignee: &ana})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, mine.Changes, []changes.Change{{Field: "assignee", Before: nil, After: "Ana"}})
	equal(t, mine.Steps, []Step{{"assignee", httpx.Object{"accountId": "acc1"}}})
	nobodys, err := PlanFor(theIssue(), Asked{Assignee: given("")}, Known{})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, nobodys.Changes, []changes.Change{{Field: "assignee", Before: "Ana", After: nil}})
	equal(t, nobodys.Steps, []Step{{"assignee", httpx.Object{"accountId": nil}}})
	planned, err := PlanFor(free, Asked{Assignee: given("")}, Known{})
	unchanged(t, planned, err, free)
}

func TestAPersonAskedForHasToBeFoundFirst(t *testing.T) {
	for name, wanted := range map[string]Asked{"named": {Assignee: given("ben")}, "me": {Me: true}} {
		_, err := PlanFor(theIssue(), wanted, Known{})
		// A library caller's own mistake, so none of this tool's kinds of error.
		if err == nil || !strings.Contains(err.Error(), "has to be found") || errs.As(err) != nil {
			t.Errorf("%s: error %v", name, err)
		}
	}
}

func TestThePersonMeantIsTheExactOneOrTheOnlyOne(t *testing.T) {
	anab := atlassianfake.Object{"accountId": "acc8", "displayName": "Anab", "active": true}
	cases := []struct {
		name    string
		text    string
		found   []Person
		account string
	}{
		{"an email", "ben@corp.example", people(atlassianfake.Ben, atlassianfake.Bea), "acc2"},
		{"an email in capitals", "BEN@CORP.EXAMPLE", people(atlassianfake.Ben, atlassianfake.Bea), "acc2"},
		{"a whole name", "bea black", people(atlassianfake.Ben, atlassianfake.Bea), "acc3"},
		{"a name among longer", "ana", people(atlassianfake.Ana, anab), "acc1"},
		{"the only one", "be", people(atlassianfake.Bea), "acc3"},
		{"the only one still here", "c", people(atlassianfake.Cal, atlassianfake.Ben), "acc2"},
		{"an email with spaces around it", "  Ben@Corp.Example ", people(atlassianfake.Ben, atlassianfake.Bea), "acc2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if chosen, err := Chosen(tc.found, tc.text, "OPS"); err != nil || chosen.AccountID != tc.account {
				t.Fatalf("chose %+v, error %v", chosen, err)
			}
		})
	}
}

func TestNobodyFoundAndSeveralFoundAreBothRefused(t *testing.T) {
	_, err := Chosen(nil, "zed", "OPS")
	nobody := refused(t, err, errs.NotFound, "nobody who can be given issues in OPS matches 'zed'")
	if !strings.Contains(nobody.Hint, "their email") {
		t.Fatalf("hint %q", nobody.Hint)
	}
	if _, err := Chosen(people(atlassianfake.Cal), "cal", "OPS"); !errs.Is(err, errs.NotFound) {
		t.Fatalf("error %v", err)
	}
	_, err = Chosen(people(atlassianfake.Ben, atlassianfake.Bea), "be", "OPS")
	several := refused(t, err, errs.Ambiguous, "2 people who can be given issues in OPS match 'be'")
	if several.Hint != "give more of the name, or the email: Ben Brown, Bea Black" {
		t.Fatalf("hint %q", several.Hint)
	}
	twins := []Person{person("acc1", "Sam"), person("acc2", "sam"), person("acc3", "Sammy")}
	_, err = Chosen(twins, "sam", "OPS")
	if !errs.Is(err, errs.Ambiguous) || errs.HintOf(err) != "give more of the name, or the email: Sam, sam" {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestALongListOfPeopleIsCutShort(t *testing.T) {
	var crowd []Person
	for number := range 12 {
		crowd = append(crowd, person(fmt.Sprintf("acc%d", number), fmt.Sprintf("Sam %d", number)))
	}
	_, err := Chosen(crowd, "sam", "OPS")
	if !errs.Is(err, errs.Ambiguous) || !strings.HasPrefix(err.Error(), "12 people") || !strings.HasSuffix(errs.HintOf(err), "Sam 8, Sam 9, ...") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
	_, err = Chosen(crowd[:10], "sam", "OPS")
	if !errs.Is(err, errs.Ambiguous) || !strings.HasSuffix(errs.HintOf(err), "Sam 8, Sam 9") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

// Its labels ------------------------------------------------------------------------------

func TestLabelsAreAddedAndRemovedEachOnItsOwn(t *testing.T) {
	planned, err := PlanFor(theIssue(), Asked{AddLabels: []string{"vip", "linux", "pci"}, RemoveLabels: []string{"linux2", "old"}}, Known{})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Changes, []changes.Change{{Field: "labels", Before: []string{"linux"}, After: []string{"linux", "vip", "pci"}}})
	equal(t, planned.Steps, []Step{{"labels", httpx.Object{"update": httpx.Object{"labels": []any{
		httpx.Object{"add": "vip"}, httpx.Object{"add": "pci"}}}}}})
	swapped, err := PlanFor(theIssue(), Asked{AddLabels: []string{"Linux"}, RemoveLabels: []string{"linux"}}, Known{})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, swapped.Changes, []changes.Change{{Field: "labels", Before: []string{"linux"}, After: []string{"Linux"}}})
	equal(t, swapped.Steps, []Step{{"labels", httpx.Object{"update": httpx.Object{"labels": []any{
		httpx.Object{"remove": "linux"}, httpx.Object{"add": "Linux"}}}}}})
}

func TestLabelsAlreadyAsAskedAreLeftAlone(t *testing.T) {
	cases := map[string]Asked{
		"has it":                   {AddLabels: []string{"linux"}},
		"has it in other capitals": {RemoveLabels: []string{"Linux"}},
		"has not got it":           {RemoveLabels: []string{"vip"}},
	}
	for name, wanted := range cases {
		t.Run(name, func(t *testing.T) {
			planned, err := PlanFor(theIssue(), wanted, Known{})
			unchanged(t, planned, err, theIssue())
		})
	}
}

func TestTheLastLabelTakenAwayLeavesNone(t *testing.T) {
	planned, err := PlanFor(theIssue(), Asked{RemoveLabels: []string{"linux"}}, Known{})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Changes, []changes.Change{{Field: "labels", Before: []string{"linux"}, After: []string{}}})
}

// Where it stands -------------------------------------------------------------------------

func TestAnIssueMovesByTheTransitionThatLeadsToTheStatus(t *testing.T) {
	planned, err := PlanFor(theIssue(), Asked{Status: given("in progress")}, Known{Transitions: []Transition{resolve, start}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Changes, []changes.Change{{Field: "status", Before: "To Do", After: "In Progress"}})
	equal(t, planned.Steps, []Step{{"status", httpx.Object{"transition": httpx.Object{"id": "11"}}}})
}

func TestAnIssueInTheStatusAlreadyIsLeftAloneWhateverItCanDo(t *testing.T) {
	there := anIssue("OPS-1", "Done", true)
	planned, err := PlanFor(there, Asked{Status: given(" done ")}, Known{Transitions: []Transition{reopen}})
	unchanged(t, planned, err, there)
	planned, err = PlanFor(there, Asked{Status: given("DONE"), Via: given("Nope")}, Known{})
	unchanged(t, planned, err, there)
}

func TestAStatusNothingLeadsToIsRefusedSayingWhereItCanGo(t *testing.T) {
	_, err := PlanFor(theIssue(), Asked{Status: given("Blocked")}, Known{Transitions: []Transition{start, resolve}})
	caught := refused(t, err, errs.Input, "OPS-1 cannot go from To Do to Blocked")
	if caught.Hint != "from there it can go to: In Progress (by Start), Done (by Resolve)" {
		t.Fatalf("hint %q", caught.Hint)
	}
	_, err = PlanFor(theIssue(), Asked{Status: given("Done")}, Known{})
	if !errs.Is(err, errs.Input) || !strings.HasPrefix(errs.HintOf(err), "nothing moves it from there for this account") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestSeveralTransitionsToOneStatusNeedOneNamed(t *testing.T) {
	moves := []Transition{start, resolve, wontDo}
	_, err := PlanFor(theIssue(), Asked{Status: given("Done")}, Known{Transitions: moves})
	caught := refused(t, err, errs.Ambiguous, "2 transitions take OPS-1 from To Do to Done")
	if caught.Hint != "say which to take: Resolve, Won't do" {
		t.Fatalf("hint %q", caught.Hint)
	}
	planned, err := PlanFor(theIssue(), Asked{Status: given("done"), Via: given("won't DO")}, Known{Transitions: moves})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Steps, []Step{{"status", httpx.Object{"transition": httpx.Object{"id": "32"}}}})
	_, err = PlanFor(theIssue(), Asked{Status: given("Done"), Via: given("Start")}, Known{Transitions: moves})
	refused(t, err, errs.Input, "OPS-1 cannot go from To Do to Done by Start")
	twins := []Transition{resolve, {ID: "33", Name: "resolve", To: "Done"}}
	_, err = PlanFor(theIssue(), Asked{Status: given("Done"), Via: given("Resolve")}, Known{Transitions: twins})
	refused(t, err, errs.Ambiguous, "2 transitions take OPS-1 from To Do to Done by Resolve")
}

func TestATransitionWhoseScreenWantsAFieldIsLeftToJira(t *testing.T) {
	done := anIssue("OPS-1", "Done", true)
	_, err := PlanFor(done, Asked{Status: given("To Do")}, Known{Transitions: []Transition{reopen}})
	caught := refused(t, err, errs.Input, "OPS-1: Reopen will not go without Reason, Severity")
	if caught.Hint != "make that move in Jira, where its screen asks for them" {
		t.Fatalf("hint %q", caught.Hint)
	}
}

// Its comments ----------------------------------------------------------------------------

func TestACommentIsSentAsADocumentOfItsLines(t *testing.T) {
	planned, err := PlanFor(theIssue(), Asked{Comment: given(" Patched.\n\nRebooted. ")}, Known{})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Changes, []changes.Change{{Field: "comment", Before: nil, After: "Patched.\nRebooted."}})
	equal(t, planned.Steps, []Step{{"comment", httpx.Object{"body": atlassianfake.Document("Patched.", "Rebooted.")}}})
}

func TestACommentSaidAlreadyIsNotSaidAgain(t *testing.T) {
	said := []string{"Seen it", "Patched.\nRebooted."}
	planned, err := PlanFor(theIssue(), Asked{Comment: given("Patched.\n Rebooted.\n")}, Known{Comments: said})
	unchanged(t, planned, err, theIssue())
	for _, other := range []string{"patched.\nRebooted.", "Patched.", "Patched. Rebooted."} {
		if planned, err := PlanFor(theIssue(), Asked{Comment: given(other)}, Known{Comments: said}); err != nil || len(planned.Steps) != 1 {
			t.Errorf("%q: %d steps, error %v", other, len(planned.Steps), err)
		}
	}
}

func TestEverythingAskedAtOnceIsSentInOneOrder(t *testing.T) {
	wanted := Asked{Assignee: given("ben"), Status: given("Done"), AddLabels: []string{"vip"}, Comment: given("Done tonight")}
	planned, err := PlanFor(theIssue(), wanted, Known{Assignee: &benBrown, Transitions: []Transition{resolve}})
	if err != nil {
		t.Fatal(err)
	}
	var changed, stepped []string
	for _, change := range planned.Changes {
		changed = append(changed, change.Field)
	}
	for _, step := range planned.Steps {
		stepped = append(stepped, step.Field)
	}
	equal(t, changed, []string{"assignee", "labels", "status", "comment"})
	equal(t, stepped, []string{"assignee", "labels", "status", "comment"})
	again := Asked{Assignee: given("ben"), Status: given("To Do"), AddLabels: []string{"linux"}, Comment: given("Seen it")}
	planned, err = PlanFor(anIssue("OPS-1", "To Do", false), again, Known{Assignee: &benBrown, Comments: []string{"Seen it"}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, planned.Steps, []Step{{"assignee", httpx.Object{"accountId": "acc2"}}})
}

// Reading what a plan needs -----------------------------------------------------------------

func keys(plans []Plan) []string {
	found := []string{}
	for _, planned := range plans {
		found = append(found, planned.Issue.Key)
	}
	return found
}

func TestEachIssueIsReadOnceInTheOrderGivenByTheKeyItHasNow(t *testing.T) {
	site := atlassianfake.New()
	jira, transport := client(t, site)
	plans, err := Read(ctx, jira, []string{"ops-3", "OLD-1", "OPS-1", "OPS-3"}, Asked{AddLabels: []string{"vip"}})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, keys(plans), []string{"OPS-3", "OPS-1"})
	equal(t, asked(transport, 0), []string{"/issue/OPS-3", "/issue/OLD-1", "/issue/OPS-1", "/issue/OPS-3"})
	for _, seen := range transport.Seen() {
		if strings.Contains(seen.URL.String(), "renderedFields") {
			t.Errorf("asked for %s", seen.URL)
		}
	}
	if len(site.Sent) != 0 {
		t.Fatalf("sent %v", site.Sent)
	}
}

func TestAnIssueNamedAgainHasNothingMoreReadAboutIt(t *testing.T) {
	jira, transport := client(t, atlassianfake.New())
	plans, err := Read(ctx, jira, []string{"OPS-1", "OLD-1", "ops-1"}, Asked{Comment: given("Hello")})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, keys(plans), []string{"OPS-1"})
	// Its comments are read the once, however many times it is named.
	equal(t, asked(transport, 0), []string{"/issue/OPS-1", "/issue/OPS-1/comment", "/issue/OLD-1", "/issue/OPS-1"})
	before := len(transport.Seen())
	if _, err := Read(ctx, jira, []string{"OPS-3", "OPS-3"}, Asked{Status: given("In Progress")}); err != nil {
		t.Fatal(err)
	}
	equal(t, asked(transport, before), []string{"/issue/OPS-3", "/issue/OPS-3/transitions", "/issue/OPS-3"})
}

func TestOnlyWhatTheRequestNeedsIsRead(t *testing.T) {
	jira, transport := client(t, atlassianfake.New())
	read := func(wanted Asked, issues ...string) []string {
		t.Helper()
		before := len(transport.Seen())
		if _, err := Read(ctx, jira, issues, wanted); err != nil {
			t.Fatal(err)
		}
		return asked(transport, before)
	}
	// OPS-2 is in progress already, so what it can do next is not asked.
	equal(t, read(Asked{Status: given("In Progress")}, "OPS-1", "OPS-2"), []string{"/issue/OPS-1", "/issue/OPS-1/transitions", "/issue/OPS-2"})
	if got := transport.Seen()[1].URL.Query().Get("expand"); got != "transitions.fields" {
		t.Fatalf("expand=%s", got)
	}
	equal(t, read(Asked{Comment: given("Seen it")}, "OPS-1"), []string{"/issue/OPS-1", "/issue/OPS-1/comment"})
	// One search a project, however many of its issues.
	equal(t, read(Asked{Assignee: given("ben br")}, "OPS-1", "OPS-2", "OPS-3"),
		[]string{"/issue/OPS-1", "/user/assignable/search", "/issue/OPS-2", "/issue/OPS-3"})
	equal(t, read(Asked{Me: true}, "OPS-1", "OPS-2"), []string{"/myself", "/issue/OPS-1", "/issue/OPS-2"})
	equal(t, read(Asked{Assignee: given("")}, "OPS-1"), []string{"/issue/OPS-1"})
}

func TestPlansAreMadeFromWhatWasRead(t *testing.T) {
	site := atlassianfake.New()
	site.Comments["OPS-2"] = []atlassianfake.Object{atlassianfake.Document("One"), atlassianfake.Document("Two"), atlassianfake.Document("Seen", "it")}
	jira, _ := client(t, site)
	read := func(wanted Asked, issues ...string) []Plan {
		t.Helper()
		plans, err := Read(ctx, jira, issues, wanted)
		if err != nil {
			t.Fatal(err)
		}
		return plans
	}
	changing := func(plans []Plan) []bool {
		var found []bool
		for _, planned := range plans {
			found = append(found, len(planned.Changes) > 0)
		}
		return found
	}
	equal(t, changing(read(Asked{Comment: given("Seen\nit")}, "OPS-1", "OPS-2", "OPS-3")), []bool{true, false, true})
	handed := read(Asked{Assignee: given("ben@corp.example")}, "OPS-1", "OPS-2")
	equal(t, [][]changes.Change{handed[0].Changes, handed[1].Changes}, [][]changes.Change{
		{{Field: "assignee", Before: "Ana", After: "Ben Brown"}},
		{{Field: "assignee", Before: nil, After: "Ben Brown"}},
	})
	equal(t, changing(read(Asked{Me: true}, "OPS-1", "OPS-2")), []bool{false, true})
	moving := read(Asked{Status: given("In Progress")}, "OPS-1", "OPS-2")
	equal(t, [][]Step{moving[0].Steps, moving[1].Steps}, [][]Step{
		{{"status", httpx.Object{"transition": httpx.Object{"id": "11"}}}},
		nil,
	})
}

func TestAnIssueThatCannotBeReadOrChangedAsAskedStopsTheReading(t *testing.T) {
	site := atlassianfake.New()
	jira, _ := client(t, site)
	vip := Asked{AddLabels: []string{"vip"}}
	cases := []struct {
		issues []string
		asked  Asked
		kind   errs.Kind
		says   string
	}{
		{[]string{"OPS-1", "OPS-99"}, vip, errs.API, "Issue does not exist"},
		{[]string{"OPS-1", "nope"}, vip, errs.Input, "not an issue key"},
		{[]string{"OPS-2", "OPS-1"}, Asked{Status: given("Done")}, errs.Ambiguous, "2 transitions take OPS-2"},
		{[]string{"OPS-1", "OPS-2"}, Asked{Status: given("Done")}, errs.Input, "OPS-1 cannot go from To Do to Done"},
		{[]string{"OPS-1"}, Asked{Assignee: given("be")}, errs.Ambiguous, "2 people"},
		{[]string{"OPS-1"}, Asked{Assignee: given("cal")}, errs.NotFound, "nobody who can be given issues in OPS"},
		{[]string{"OPS-1"}, Asked{}, errs.Input, "nothing to change"},
	}
	for _, tc := range cases {
		plans, err := Read(ctx, jira, tc.issues, tc.asked)
		if found := errs.As(err); found == nil || found.Kind != tc.kind || !strings.Contains(found.Message, tc.says) || plans != nil {
			t.Errorf("%v: plans %v, error %v", tc.issues, plans, err)
		}
	}
	if len(site.Sent) != 0 {
		t.Fatalf("sent %v", site.Sent)
	}
}

// Carrying plans out ------------------------------------------------------------------------

func TestPlansAreCarriedOutThroughTheClientOnlyWithWrite(t *testing.T) {
	site := atlassianfake.New()
	jira, _ := client(t, site)
	wanted := Asked{Status: given("In Progress"), Comment: given("Starting")}
	plans, err := Read(ctx, jira, []string{"OPS-1", "OPS-2"}, wanted)
	if err != nil {
		t.Fatal(err)
	}
	dry, stopped, err := CarryOut(ctx, jira, plans, false, changes.MaxChanges)
	if err != nil || stopped != nil || len(site.Sent) != 0 {
		t.Fatalf("sent %v, stopped %v, error %v", site.Sent, stopped, err)
	}
	equal(t, results(dry), []string{"to change", "to change"})
	done, stopped, err := CarryOut(ctx, jira, plans, true, changes.MaxChanges)
	if err != nil || stopped != nil {
		t.Fatalf("stopped %v, error %v", stopped, err)
	}
	equal(t, results(done), []string{"changed", "changed"})
	starting := httpx.Object{"body": atlassianfake.Document("Starting")}
	equal(t, sent(site), []string{
		change("POST", "/issue/OPS-1/transitions", httpx.Object{"transition": httpx.Object{"id": "11"}}),
		change("POST", "/issue/OPS-1/comment", starting),
		change("POST", "/issue/OPS-2/comment", starting),
	})
	again, err := Read(ctx, jira, []string{"OPS-1", "OPS-2"}, wanted)
	if err != nil || len(again) != 2 || len(again[0].Changes) != 0 || len(again[1].Changes) != 0 {
		t.Fatalf("plans %+v, error %v", again, err)
	}
	same, _, err := CarryOut(ctx, jira, again, true, changes.MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, results(same), []string{"as asked already", "as asked already"})
	if len(site.Sent) != 3 {
		t.Fatalf("sent %v", sent(site))
	}
}

func TestMoreIssuesThanTheLimitChangeNone(t *testing.T) {
	site := atlassianfake.New()
	jira, _ := client(t, site)
	plans, err := Read(ctx, jira, []string{"OPS-1", "OPS-2", "OPS-3"}, Asked{AddLabels: []string{"vip"}})
	if err != nil {
		t.Fatal(err)
	}
	outcomes, stopped, err := CarryOut(ctx, jira, plans, true, 2)
	refused(t, err, errs.Input, "3 issues would change, and the most in one run is 2")
	if outcomes != nil || stopped != nil || len(site.Sent) != 0 {
		t.Fatalf("outcomes %v, stopped %v, sent %v", outcomes, stopped, site.Sent)
	}
	if changes.MaxChanges != 20 {
		t.Fatalf("one run changes %d", changes.MaxChanges)
	}
}

func TestAChangeRefusedStopsTheRest(t *testing.T) {
	site := atlassianfake.New()
	site.Refuse["OPS-2"] = httpfake.Status(403, atlassianfake.Object{"errorMessages": []any{"You do not have permission."}})
	jira, _ := client(t, site)
	plans, err := Read(ctx, jira, []string{"OPS-1", "OPS-2", "OPS-3"}, Asked{AddLabels: []string{"vip"}})
	if err != nil {
		t.Fatal(err)
	}
	outcomes, stopped, err := CarryOut(ctx, jira, plans, true, changes.MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, results(outcomes), []string{"changed", "failed", "not attempted"})
	if stopped == nil || stopped.Kind != errs.API || stopped.Status != 403 {
		t.Fatalf("stopped %v", stopped)
	}
	var paths []string
	for _, change := range site.Sent {
		paths = append(paths, change.Path)
	}
	equal(t, paths, []string{"/issue/OPS-1", "/issue/OPS-2"})
}

// A reader that fails part way: Read gives its error, and plans nothing.
type failing struct {
	Source
	fails string
}

func (f failing) Me(ctx context.Context) (Person, error) {
	if f.fails == "me" {
		return Person{}, errs.APIf("no me")
	}
	return f.Source.Me(ctx)
}

func (f failing) Assignable(ctx context.Context, project, query string) ([]Person, error) {
	if f.fails == "people" {
		return nil, errs.APIf("no people")
	}
	return f.Source.Assignable(ctx, project, query)
}

func (f failing) Transitions(ctx context.Context, key string) ([]Transition, error) {
	if f.fails == "transitions" {
		return nil, errs.APIf("no transitions")
	}
	return f.Source.Transitions(ctx, key)
}

func (f failing) Comments(ctx context.Context, key string) ([]string, error) {
	if f.fails == "comments" {
		return nil, errs.APIf("no comments")
	}
	return f.Source.Comments(ctx, key)
}

func TestAnythingThatCannotBeReadStopsTheReading(t *testing.T) {
	jira, _ := client(t, atlassianfake.New())
	cases := map[string]Asked{
		"me":          {Me: true},
		"people":      {Assignee: given("ben")},
		"transitions": {Status: given("In Progress")},
		"comments":    {Comment: given("Hello")},
	}
	for fails, wanted := range cases {
		plans, err := Read(ctx, failing{jira, fails}, []string{"OPS-1"}, wanted)
		if !errs.Is(err, errs.API) || err.Error() != "no "+fails || plans != nil {
			t.Errorf("%s: plans %v, error %v", fails, plans, err)
		}
	}
	if !slices.Equal(keys(nil), []string{}) {
		t.Fatal("no plans have no keys")
	}
}

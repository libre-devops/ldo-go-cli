package jira

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/atlassian"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/httpx"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
	"github.com/libre-devops/ldo-go-cli/internal/core/yamltext"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/atlassianfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
)

var ctx = context.Background()

var profile = atlassian.Profile{Name: "env", Site: atlassianfake.Site, Email: atlassianfake.Email, TokenEnv: atlassian.TokenEnv}

var secrets = keychain.Source{Getenv: func(name string) string { return atlassianfake.Env[name] }}

func client(t *testing.T, site *atlassianfake.Fake) (*Client, *httpfake.Transport) {
	t.Helper()
	return over(t, site.Handler)
}

// over is a client whose requests go to handler.
func over(t *testing.T, handler httpfake.Handler) (*Client, *httpfake.Transport) {
	t.Helper()
	http, transport := httpfake.Client(handler)
	found, err := New(profile, secrets, http)
	if err != nil {
		t.Fatal(err)
	}
	return found, transport
}

// patient is a client as New makes one, but for its waits between attempts, which are
// counted: no test waits on a real clock.
func patient(t *testing.T, handler httpfake.Handler) (*Client, *[]time.Duration) {
	t.Helper()
	http, _ := httpfake.Client(handler)
	token, err := atlassian.TokenFor(profile, secrets)
	if err != nil {
		t.Fatal(err)
	}
	waits := []time.Duration{}
	api, err := httpx.New(httpx.Options{
		BaseURL: profile.Site, Name: "Jira", AuthScheme: "Basic", HTTPClient: http, ErrorHints: atlassian.ErrorHints,
		Token: &httpx.TokenSource{Token: func(context.Context) (string, error) { return token.Authorization(), nil }},
		Sleep: func(wait time.Duration) { waits = append(waits, wait) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return &Client{API: api}, &waits
}

// ordered is JSON read with its keys in the order written, as a transition is read.
func ordered(t *testing.T, text string) yamltext.Ordered {
	t.Helper()
	decoded, err := yamltext.Decode([]byte(text), false)
	found, ok := decoded.(yamltext.Ordered)
	if err != nil || !ok {
		t.Fatalf("%s: %v", text, err)
	}
	return found
}

func TestIssuesArePagedByTokenUpToTheLimit(t *testing.T) {
	jira, transport := client(t, atlassianfake.New())
	found, err := jira.Issues(ctx, "project = OPS", 4)
	if err != nil || len(found) != 4 {
		t.Fatal(found, err)
	}
	if len(transport.Seen()) != 1 || transport.Seen()[0].URL.Query().Get("maxResults") != "4" {
		t.Error(transport.Paths())
	}
	every, _ := jira.Issues(ctx, DefaultJQL, 50)
	second := every[1]
	if len(every) != 5 || second.Key != "OPS-2" || second.Status != "In Progress" || second.StatusCategory != "In Progress" ||
		second.Assignee != "" || second.Reporter != "Ben" || second.Project != "OPS" || strings.Join(second.Labels, ",") != "linux" ||
		second.URL != "https://contoso.atlassian.net/browse/OPS-2" || second.Updated.Format(time.RFC3339) != "2026-09-25T09:00:00Z" {
		t.Errorf("%+v", second)
	}
	if _, err := jira.Issues(ctx, "", 0); !errs.Is(err, errs.Input) {
		t.Error(err)
	}
}

func TestPagesAreFollowedUntilTheLast(t *testing.T) {
	site := atlassianfake.New()
	for number := 6; number <= 130; number++ {
		site.Issues = append(site.Issues, atlassianfake.IssueRecord(fmt.Sprintf("OPS-%d", number), "more", "To Do", "To Do", true))
	}
	jira, transport := client(t, site)
	found, err := jira.Issues(ctx, DefaultJQL, 120)
	if err != nil || len(found) != 120 || len(transport.Seen()) != 2 || transport.Seen()[1].URL.Query().Get("nextPageToken") != "100" {
		t.Error(len(found), err, transport.Paths())
	}
}

func TestAnUnboundedQueryIsRefusedByJira(t *testing.T) {
	jira, _ := client(t, atlassianfake.New())
	if _, err := jira.Issues(ctx, "ORDER BY created", 5); err == nil || !strings.Contains(err.Error(), "Unbounded JQL") {
		t.Error(err)
	}
}

func TestAnIssueCarriesItsDescriptionAsMarkdown(t *testing.T) {
	jira, _ := client(t, atlassianfake.New())
	issue, err := jira.Issue(ctx, " ops-1 ")
	if err != nil || issue.Key != "OPS-1" || issue.Description != "Patch **web01** tonight.\n\n- drain" || issue.Raw["key"] != "OPS-1" {
		t.Fatalf("%+v %v", issue, err)
	}
	for _, bad := range []string{"OPS", "OPS-0", "OPS-1/../x"} {
		if _, err := jira.Issue(ctx, bad); !errs.Is(err, errs.Input) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, err := jira.Issue(ctx, "OPS-99"); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Error(err)
	}
}

func TestProjectsAreEveryPage(t *testing.T) {
	jira, _ := client(t, atlassianfake.New())
	found, err := jira.Projects(ctx)
	if err != nil || len(found) != 2 || found[0].Key != "OPS" || found[1].Type != "business" || found[1].URL != "https://contoso.atlassian.net/browse/SEC" {
		t.Error(found, err)
	}
	me, _ := jira.Whoami(ctx)
	if me["displayName"] != "Ana" || jira.Site() != atlassianfake.Site {
		t.Error(me)
	}
}

// Models ------------------------------------------------------------------------------------

func TestAnIssueReadsEveryFieldAndToleratesTheMissingOnes(t *testing.T) {
	found := IssueFrom(atlassianfake.IssueRecord("OPS-7", "Patch", "Done", "Done", true), atlassianfake.Site, "")
	if found.Status != "Done" || found.StatusCategory != "Done" || found.Assignee != "Ana" || strings.Join(found.Labels, ",") != "linux" {
		t.Errorf("%+v", found)
	}
	if found.Updated.Format(time.RFC3339) != "2026-09-25T09:00:00Z" || found.AssigneeID != "acc1" {
		t.Errorf("%+v", found)
	}
	bare := IssueFrom(httpx.Object{"key": "OPS-8", "fields": httpx.Object{}}, atlassianfake.Site, "")
	if bare.Assignee != "" || bare.Priority != "" || !bare.Created.IsZero() || bare.AssigneeID != "" {
		t.Errorf("%+v", bare)
	}
	if free := IssueFrom(atlassianfake.IssueRecord("OPS-9", "Free", "To Do", "To Do", false), atlassianfake.Site, ""); free.AssigneeID != "" {
		t.Errorf("%+v", free)
	}
}

func TestAPersonIsReadWithWhatTheirPrivacySettingsShow(t *testing.T) {
	shown := PersonFrom(httpx.Object{"accountId": "acc1", "displayName": "Ana", "emailAddress": "ana@corp.example"})
	equal(t, shown, Person{AccountID: "acc1", Name: "Ana", Email: "ana@corp.example", Active: true})
	hidden := PersonFrom(httpx.Object{"accountId": "acc3", "displayName": "Bea", "emailAddress": nil})
	if hidden.Email != "" || !hidden.Active {
		t.Errorf("%+v", hidden)
	}
	if PersonFrom(httpx.Object{"accountId": "acc4", "active": false}).Active {
		t.Error("someone who has left is not active")
	}
	if !PersonFrom(httpx.Object{"accountId": "acc5", "active": "no"}).Active {
		t.Error("only false is not active")
	}
}

func TestATransitionNeedsTheFieldsItsScreenRequiresThatHaveNoDefault(t *testing.T) {
	found := TransitionFrom(ordered(t, `{
		"id": "31",
		"name": "Resolve",
		"to": {"name": "Done", "statusCategory": {"name": "Done"}},
		"fields": {
			"resolution": {"name": "Resolution", "required": true, "hasDefaultValue": false},
			"customfield_1": {"required": true},
			"assignee": {"name": "Assignee", "required": false},
			"priority": {"name": "Priority", "required": true, "hasDefaultValue": true},
			"odd": "not a field"
		}
	}`))
	equal(t, found, Transition{ID: "31", Name: "Resolve", To: "Done", Needs: []string{"Resolution", "customfield_1"}})
	bare := TransitionFrom(ordered(t, `{"id": "2"}`))
	if bare.Name != "" || bare.To != "" || len(bare.Needs) != 0 {
		t.Errorf("%+v", bare)
	}
}

// A key Jira sent twice is read once, with what it last held, as JSON read into a map has
// it (and as the Python ldo reads it), and the fields keep the order they were sent in.
func TestATransitionsFieldsKeepTheirOrderAndAKeySentTwiceIsReadOnce(t *testing.T) {
	found := TransitionFrom(ordered(t, `{
		"id": "1", "id": "41", "name": "Reopen", "to": {"name": "Done"}, "to": {"name": "To Do"},
		"fields": {"zeta": {"required": false}},
		"fields": {
			"severity": {"name": "Severity", "required": true},
			"reason": {"name": "Reason", "required": false},
			"area": {"name": "Area", "required": true, "required": false},
			"reason": {"name": "Reason", "required": true, "hasDefaultValue": true, "hasDefaultValue": false}
		}
	}`))
	equal(t, found, Transition{ID: "41", Name: "Reopen", To: "To Do", Needs: []string{"Severity", "Reason"}})
}

// Reading for a change ------------------------------------------------------------------------

func TestAnIssueReadForAChangeIsReadWithoutItsDescription(t *testing.T) {
	jira, transport := client(t, atlassianfake.New())
	found, err := jira.IssueAsItStands(ctx, " ops-2 ")
	if err != nil || found.Key != "OPS-2" || found.Description != "" || found.AssigneeID != "" {
		t.Fatalf("%+v %v", found, err)
	}
	last := transport.Seen()[0].URL
	if last.Query().Has("expand") || strings.Contains(last.String(), "description") || last.Query().Get("fields") != Fields {
		t.Errorf("asked for %s", last)
	}
	if mine, err := jira.IssueAsItStands(ctx, "OPS-1"); err != nil || mine.AssigneeID != "acc1" {
		t.Errorf("%+v %v", mine, err)
	}
	// An issue that moved to another project answers to the key it had.
	if moved, err := jira.Issue(ctx, "OLD-1"); err != nil || moved.Key != "OPS-1" {
		t.Errorf("%+v %v", moved, err)
	}
	if _, err := jira.IssueAsItStands(ctx, "OPS-1/../OPS-2"); !errs.Is(err, errs.Input) {
		t.Errorf("error %v", err)
	}
}

func TestMeIsWhoeverTheTokenIsFor(t *testing.T) {
	jira, _ := client(t, atlassianfake.New())
	me, err := jira.Me(ctx)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, me, Person{AccountID: "acc1", Name: "Ana", Email: atlassianfake.Email, Active: true})
	refusing, _ := over(t, func(*http.Request) httpfake.Reply { return httpfake.Status(401, httpx.Object{}) })
	if nobody, err := refusing.Me(ctx); !errs.Is(err, errs.API) || nobody != (Person{}) {
		t.Fatalf("%+v %v", nobody, err)
	}
}

func TestCommentsAreEveryPageOfThemAsText(t *testing.T) {
	site := atlassianfake.New()
	site.Comments["OPS-1"] = []atlassianfake.Object{
		atlassianfake.Document("One"), atlassianfake.Document("Two", "lines"), atlassianfake.Document("Three")}
	jira, transport := client(t, site)
	said, err := jira.Comments(ctx, "ops-1")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, said, []string{"One", "Two\nlines", "Three"})
	var pages []string
	for _, seen := range transport.Seen() {
		if seen.URL.Path != "/rest/api/3/issue/OPS-1/comment" || len(seen.URL.Query()) != 2 {
			t.Errorf("asked for %s", seen.URL)
		}
		pages = append(pages, "startAt="+seen.URL.Query().Get("startAt")+"&maxResults="+seen.URL.Query().Get("maxResults"))
	}
	equal(t, pages, []string{"startAt=0&maxResults=100", "startAt=2&maxResults=100"})
	if none, err := jira.Comments(ctx, "OPS-2"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("%v %v", none, err)
	}
	before := len(transport.Seen())
	_, err = jira.Comments(ctx, "OPS-1/../OPS-2")
	if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "not an issue key") || len(transport.Seen()) != before {
		t.Errorf("error %v", err)
	}
	if _, err := jira.Comments(ctx, "OPS-99"); !errs.Is(err, errs.API) {
		t.Errorf("error %v", err)
	}
}

func TestCommentsStopWhenAPageIsEmptyOrSaysNoTotal(t *testing.T) {
	replies := []atlassianfake.Object{
		{"comments": []any{atlassianfake.Object{"body": atlassianfake.Document("One")}}, "total": 5},
		{"comments": []any{}, "total": 5},
		{"comments": []any{atlassianfake.Object{"body": atlassianfake.Document("Only")}}},
	}
	jira, _ := over(t, func(*http.Request) httpfake.Reply {
		reply := replies[0]
		replies = replies[1:]
		return httpfake.JSON(reply)
	})
	first, err := jira.Comments(ctx, "OPS-1")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, first, []string{"One"})
	second, err := jira.Comments(ctx, "OPS-1")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, second, []string{"Only"})
}

func TestTransitionsAreTheMovesAnIssueCanMakeWithWhatEachNeeds(t *testing.T) {
	site := atlassianfake.New()
	jira, transport := client(t, site)
	moves, err := jira.Transitions(ctx, "ops-1")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, moves, []Transition{{ID: "11", Name: "Start", To: "In Progress"}, {ID: "12", Name: "Start review", To: "In Review"}})
	asked := transport.Seen()[0].URL
	if asked.Path != "/rest/api/3/issue/OPS-1/transitions" || asked.RawQuery != "expand=transitions.fields" {
		t.Errorf("asked for %s", asked)
	}
	site.Issues[0]["fields"].(atlassianfake.Object)["status"].(atlassianfake.Object)["name"] = "Done"
	back, err := jira.Transitions(ctx, "OPS-1")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, back, []Transition{{ID: "41", Name: "Reopen", To: "To Do", Needs: []string{"Reason"}}})
}

func TestATransitionThatCannotBeMadeNowIsNotAmongThem(t *testing.T) {
	moves := []any{
		httpx.Object{"id": "1", "name": "Go", "to": httpx.Object{"name": "Done"}, "isAvailable": false},
		httpx.Object{"id": "2", "name": "Wait", "to": httpx.Object{"name": "Waiting"}},
		"not a transition",
	}
	jira, _ := over(t, func(*http.Request) httpfake.Reply { return httpfake.JSON(httpx.Object{"transitions": moves}) })
	found, err := jira.Transitions(ctx, "OPS-1")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, move := range found {
		ids = append(ids, move.ID)
	}
	equal(t, ids, []string{"2", ""})
}

func TestTransitionsThatAreNotAnObjectOfJSONAreAnError(t *testing.T) {
	cases := map[string]struct {
		reply httpfake.Reply
		says  string
	}{
		"not JSON":      {httpfake.Reply{Status: 200, Body: httpfake.Text{Content: "<html>"}}, "Jira: GET /rest/api/3/issue/OPS-1/transitions did not return JSON"},
		"nothing":       {httpfake.Reply{Status: 200, Body: []byte{}}, "Jira: GET /rest/api/3/issue/OPS-1/transitions did not return JSON"},
		"a list":        {httpfake.JSON([]any{}), "Jira: GET /rest/api/3/issue/OPS-1/transitions did not return a JSON object"},
		"refused":       {httpfake.Status(404, httpx.Object{"errorMessages": []any{"Issue does not exist."}}), "Jira: HTTP 404: Issue does not exist."},
		"no key at all": {httpfake.JSON(httpx.Object{}), ""},
	}
	for name, tc := range cases {
		jira, _ := over(t, func(*http.Request) httpfake.Reply { return tc.reply })
		found, err := jira.Transitions(ctx, "OPS-1")
		if tc.says == "" {
			if err != nil || found == nil || len(found) != 0 {
				t.Errorf("%s: %v %v", name, found, err)
			}
			continue
		}
		if !errs.Is(err, errs.API) || err.Error() != tc.says || found != nil {
			t.Errorf("%s: %v %v", name, found, err)
		}
	}
	jira, transport := client(t, atlassianfake.New())
	if _, err := jira.Transitions(ctx, "OPS-1?expand=x"); !errs.Is(err, errs.Input) || len(transport.Seen()) != 0 {
		t.Errorf("error %v", err)
	}
}

func TestPeopleWhoCanBeGivenAProjectsIssuesAreFoundByWhatTheyStartWith(t *testing.T) {
	jira, transport := client(t, atlassianfake.New())
	found, err := jira.Assignable(ctx, "OPS", " be ")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, found, []Person{
		{AccountID: "acc2", Name: "Ben Brown", Email: "ben@corp.example", Active: true},
		{AccountID: "acc3", Name: "Bea Black", Email: "", Active: true},
	})
	asked := transport.Seen()[0].URL
	if asked.Path != "/rest/api/3/user/assignable/search" || len(asked.Query()) != 3 ||
		asked.Query().Get("project") != "OPS" || asked.Query().Get("query") != "be" || asked.Query().Get("maxResults") != "50" {
		t.Errorf("asked for %s", asked)
	}
	if gone, err := jira.Assignable(ctx, "OPS", "cal"); err != nil || len(gone) != 1 || gone[0].Active {
		t.Errorf("%+v %v", gone, err)
	}
	if none, err := jira.Assignable(ctx, "SEC", "ben"); err != nil || none == nil || len(none) != 0 {
		t.Errorf("%+v %v", none, err)
	}
	if _, err := jira.Assignable(ctx, "NOPE", "ana"); !errs.Is(err, errs.API) || !strings.Contains(err.Error(), "No project could be found") {
		t.Errorf("error %v", err)
	}
}

func TestASearchForPeopleIsCheckedBeforeItIsSent(t *testing.T) {
	cases := []struct{ name, project, query, says string }{
		{"a project that is not a key", "OPS&x=1", "ana", "'OPS&x=1' is not a project key"},
		{"no project", "", "ana", "'' is not a project key"},
		{"a project and a line break", "OPS\n", "ana", `'OPS\n' is not a project key`},
		{"nothing to find by", "OPS", " ", "a person is found by one line of text: a name or an email"},
		{"two lines", "OPS", "ana\nben", "a person is found by one line of text: a name or an email"},
	}
	for _, tc := range cases {
		jira, transport := client(t, atlassianfake.New())
		found, err := jira.Assignable(ctx, tc.project, tc.query)
		if !errs.Is(err, errs.Input) || err.Error() != tc.says || found != nil || len(transport.Seen()) != 0 {
			t.Errorf("%s: %v, error %v, asked %v", tc.name, found, err, transport.Paths())
		}
	}
}

// Changing an issue ---------------------------------------------------------------------------

func TestAPlansStepsAreEachSentTheirOwnWayInOrder(t *testing.T) {
	site := atlassianfake.New()
	jira, _ := client(t, site)
	plans, err := Read(ctx, jira, []string{"ops-2"}, Asked{
		Assignee:     given("ben@corp.example"),
		Status:       given("To Do"),
		AddLabels:    []string{"vip"},
		RemoveLabels: []string{"linux"},
		Comment:      given("Stopped"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := jira.Change(ctx, plans[0]); err != nil {
		t.Fatal(err)
	}
	equal(t, sent(site), []string{
		change("PUT", "/issue/OPS-2/assignee", httpx.Object{"accountId": "acc2"}),
		change("PUT", "/issue/OPS-2", httpx.Object{"update": httpx.Object{"labels": []any{httpx.Object{"remove": "linux"}, httpx.Object{"add": "vip"}}}}),
		change("POST", "/issue/OPS-2/transitions", httpx.Object{"transition": httpx.Object{"id": "21"}}),
		change("POST", "/issue/OPS-2/comment", httpx.Object{"body": atlassianfake.Document("Stopped")}),
	})
	after, err := jira.IssueAsItStands(ctx, "OPS-2")
	if err != nil || after.Assignee != "Ben Brown" || after.Status != "To Do" || strings.Join(after.Labels, ",") != "vip" {
		t.Fatalf("%+v %v", after, err)
	}
	said, err := jira.Comments(ctx, "OPS-2")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, said, []string{"Stopped"})
	if err := jira.Change(ctx, Plan{Issue: after}); err != nil || len(site.Sent) != 4 {
		t.Fatalf("sent %v, error %v", sent(site), err)
	}
}

// What is sent is JSON, each change's own, and nothing but the change asked for.
func TestAChangeIsSentAsJSONToTheIssueItIsFor(t *testing.T) {
	site := atlassianfake.New()
	jira, transport := client(t, site)
	plans, err := Read(ctx, jira, []string{"OPS-1"}, Asked{Assignee: given(""), Comment: given("Hello\nthere")})
	if err != nil {
		t.Fatal(err)
	}
	before := len(transport.Seen())
	if err := jira.Change(ctx, plans[0]); err != nil {
		t.Fatal(err)
	}
	made := transport.Seen()[before:]
	if len(made) != 2 {
		t.Fatalf("sent %d requests", len(made))
	}
	wanted := []struct{ method, path, body string }{
		{"PUT", "/rest/api/3/issue/OPS-1/assignee", `{"accountId":null}`},
		{"POST", "/rest/api/3/issue/OPS-1/comment", `{"body":{"content":[{"content":[{"text":"Hello","type":"text"}],"type":"paragraph"},` +
			`{"content":[{"text":"there","type":"text"}],"type":"paragraph"}],"type":"doc","version":1}}`},
	}
	for index, seen := range made {
		want := wanted[index]
		if seen.Method != want.method || seen.URL.Path != want.path || seen.URL.RawQuery != "" || seen.Body != want.body ||
			seen.Header.Get("Content-Type") != "application/json" {
			t.Errorf("sent %s %s %s", seen.Method, seen.URL, seen.Body)
		}
	}
}

func TestAPlanForSomethingThatIsNotAnIssueKeyIsNeverSent(t *testing.T) {
	// A plan is made from what Jira said, but one made by hand goes into a path all the same.
	cases := map[string]string{
		"a path": "OPS-1/../OPS-2", "a query": "OPS-1?notifyUsers=false", "none": "", "a line break": "OPS-1\nOPS-2"}
	for name, key := range cases {
		site := atlassianfake.New()
		jira, transport := client(t, site)
		notOne := IssueFrom(httpx.Object{"key": key, "fields": httpx.Object{}}, atlassianfake.Site, "")
		planned := Plan{Issue: notOne, Steps: []Step{{"comment", httpx.Object{"body": atlassianfake.Document("Hello")}}}}
		err := jira.Change(ctx, planned)
		if !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "is not an issue key") || errs.HintOf(err) != "e.g. OPS-123" {
			t.Errorf("%s: error %v", name, err)
		}
		if len(transport.Seen()) != 0 || len(site.Sent) != 0 {
			t.Errorf("%s: asked %v", name, transport.Paths())
		}
	}
}

// A step is one of the four a plan is made of: one made by hand of anything else is the
// caller's own mistake, and nothing is sent for it.
func TestAStepThatIsNoneOfTheFourIsNotSent(t *testing.T) {
	site := atlassianfake.New()
	jira, transport := client(t, site)
	issue := theIssue()
	err := jira.Change(ctx, Plan{Issue: issue, Steps: []Step{{"summary", httpx.Object{"summary": "Hello"}}}})
	if err == nil || errs.As(err) != nil || err.Error() != `nothing sends a change to "summary"` {
		t.Fatalf("error %v", err)
	}
	if len(transport.Seen()) != 0 {
		t.Fatalf("asked %v", transport.Paths())
	}
}

func TestAnIssueIsGivenToNobodyWithANullAccount(t *testing.T) {
	site := atlassianfake.New()
	jira, _ := client(t, site)
	plans, err := Read(ctx, jira, []string{"OPS-1"}, Asked{Assignee: given("")})
	if err != nil {
		t.Fatal(err)
	}
	if err := jira.Change(ctx, plans[0]); err != nil {
		t.Fatal(err)
	}
	equal(t, sent(site), []string{change("PUT", "/issue/OPS-1/assignee", httpx.Object{"accountId": nil})})
	if after, err := jira.IssueAsItStands(ctx, "OPS-1"); err != nil || after.Assignee != "" || after.AssigneeID != "" {
		t.Fatalf("%+v %v", after, err)
	}
}

func TestAChangeRefusedSaysWhatChangingAnIssueTakes(t *testing.T) {
	site := atlassianfake.New()
	site.Refuse["OPS-1"] = httpfake.Status(403, atlassianfake.Object{"errorMessages": []any{"You do not have permission."}})
	jira, _ := client(t, site)
	plans, err := Read(ctx, jira, []string{"OPS-1"}, Asked{AddLabels: []string{"vip"}, Comment: given("Hello")})
	if err != nil {
		t.Fatal(err)
	}
	caught := errs.As(jira.Change(ctx, plans[0]))
	if caught == nil || caught.Kind != errs.API || caught.Status != 403 || caught.Hint != WriteHint {
		t.Fatalf("error %+v", caught)
	}
	if caught.Message != "Jira: HTTP 403: You do not have permission." || !strings.Contains(WriteHint, "Add Comments") {
		t.Fatalf("message %q", caught.Message)
	}
	// The step that was refused is the last one sent.
	var paths []string
	for _, one := range site.Sent {
		paths = append(paths, one.Path)
	}
	equal(t, paths, []string{"/issue/OPS-1"})
}

func TestAChangeJiraWillNotMakeSaysWhyInJirasWords(t *testing.T) {
	jira, _ := client(t, atlassianfake.New())
	issue, err := jira.Issue(ctx, "OPS-1")
	if err != nil {
		t.Fatal(err)
	}
	reopen := Plan{Issue: issue, Steps: []Step{{"status", httpx.Object{"transition": httpx.Object{"id": "41"}}}}}
	caught := errs.As(jira.Change(ctx, reopen))
	if caught == nil || caught.Kind != errs.API || caught.Status != 400 || caught.Hint == WriteHint ||
		!strings.Contains(caught.Message, "Transition id is not valid for this issue.") {
		t.Fatalf("error %+v", caught)
	}
	nobody := Plan{Issue: issue, Steps: []Step{{"assignee", httpx.Object{"accountId": "gone"}}}}
	if err := jira.Change(ctx, nobody); !errs.Is(err, errs.API) || !strings.Contains(err.Error(), "assignee: User does not exist.") {
		t.Fatalf("error %v", err)
	}
}

func TestOnlyAChangeThatIsSafeToRepeatIsSentAgain(t *testing.T) {
	// A comment sent twice is there twice, and a transition taken twice may move the issue
	// on again: neither is sent again once it may have been taken.
	cases := []struct {
		name     string
		field    string
		body     httpx.Object
		attempts int
	}{
		{"a comment", "comment", httpx.Object{"body": atlassianfake.Document("Hello")}, 1},
		{"a transition", "status", httpx.Object{"transition": httpx.Object{"id": "11"}}, 1},
		{"labels", "labels", httpx.Object{"update": httpx.Object{"labels": []any{httpx.Object{"add": "vip"}}}}, 2},
		{"an assignee", "assignee", httpx.Object{"accountId": "acc2"}, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			site := atlassianfake.New()
			var asked []string
			jira, waits := patient(t, func(request *http.Request) httpfake.Reply {
				if request.Method == http.MethodGet {
					return site.Handler(request)
				}
				asked = append(asked, request.Method)
				if len(asked) == 1 {
					return httpfake.Reply{Err: errors.New("the line dropped")}
				}
				return site.Handler(request)
			})
			issue, err := jira.IssueAsItStands(ctx, "OPS-1")
			if err != nil {
				t.Fatal(err)
			}
			err = jira.Change(ctx, Plan{Issue: issue, Steps: []Step{{tc.field, tc.body}}})
			if tc.attempts == 1 {
				if !errs.Is(err, errs.API) || !strings.Contains(errs.HintOf(err), "it was not sent again") {
					t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if len(asked) != tc.attempts || len(*waits) != tc.attempts-1 {
				t.Fatalf("asked %v, waits %v", asked, *waits)
			}
		})
	}
}

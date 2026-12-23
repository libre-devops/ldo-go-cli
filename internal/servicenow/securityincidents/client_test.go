package securityincidents

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/snowfake"
	"github.com/libre-devops/ldo-go-cli/internal/servicenow"
	"github.com/libre-devops/ldo-go-cli/internal/servicenow/instance"
)

var ctx = context.Background()

// client is a client for whatever answers, and the requests it sends.
func client(t *testing.T, answers func(*http.Request) httpfake.Reply) (*Client, *httpfake.Transport) {
	t.Helper()
	sender, transport := httpfake.Client(answers)
	basic, err := servicenow.NewBasic(snowfake.Username, snowfake.Password)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := servicenow.NewTables(snowfake.Instance, basic.Source(), basic.Scheme(), sender)
	if err != nil {
		t.Fatal(err)
	}
	return New(tables), transport
}

// installed is an instance with Security Incident Response, and a client for it.
func installed(t *testing.T) (*snowfake.Fake, *Client, *httpfake.Transport) {
	t.Helper()
	fake := snowfake.New().AddSecurityIncidents()
	sir, transport := client(t, fake.Handler)
	return fake, sir, transport
}

// lastQuery is the encoded query last sent.
func lastQuery(transport *httpfake.Transport) string {
	seen := transport.Seen()
	return seen[len(seen)-1].URL.Query().Get("sysparm_query")
}

func numbers(found []SecurityIncident) string {
	names := make([]string, len(found))
	for index, one := range found {
		names[index] = one.Number
	}
	return strings.Join(names, ",")
}

func TestTheHierarchyIsTheTableAndThoseItExtendsNearestFirst(t *testing.T) {
	_, sir, transport := installed(t)
	found, err := sir.Hierarchy(ctx, Table)
	if err != nil || strings.Join(found, ",") != "sn_si_incident,sm_order,task" {
		t.Fatal(found, err)
	}
	if _, err := sir.Hierarchy(ctx, Table); err != nil || len(transport.Seen()) != 3 {
		t.Errorf("asked %d times: %v", len(transport.Seen()), err)
	}
}

func TestAHierarchyThatLoopsStops(t *testing.T) {
	fake, sir, _ := installed(t)
	fake.Tables["sys_db_object"] = []snowfake.Row{
		{"name": Table, "super_class.name": "task"}, {"name": "task", "super_class.name": Table}}
	if found, err := sir.Hierarchy(ctx, Table); err != nil || strings.Join(found, ",") != "sn_si_incident,task" {
		t.Error(found, err)
	}
}

func TestWithoutSecurityIncidentResponseThereIsNoHierarchy(t *testing.T) {
	sir, _ := client(t, snowfake.New().Handler)
	_, err := sir.Hierarchy(ctx, Table)
	if !errs.Is(err, errs.NotFound) || err.Error() != "this instance has no sn_si_incident table" || !strings.Contains(errs.HintOf(err), "is not installed") {
		t.Error(err)
	}
	// Another table that is missing says nothing about the application.
	if _, err := sir.Hierarchy(ctx, "cmn_location"); !errs.Is(err, errs.NotFound) || errs.HintOf(err) != "" {
		t.Error(err)
	}
	if _, err := sir.Fields(ctx); !errs.Is(err, errs.NotFound) {
		t.Error(err)
	}
}

func TestATableNameThatCouldChangeAQueryIsRefused(t *testing.T) {
	sir, transport := client(t, snowfake.New().Handler)
	if _, err := sir.Hierarchy(ctx, "task^ORname=x"); !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "not a ServiceNow table name") {
		t.Error(err)
	}
	if _, _, err := sir.Reference(ctx, "task^ORname=x", "x"); !errs.Is(err, errs.Input) || len(transport.Seen()) != 0 {
		t.Error(err)
	}
}

func TestFieldsAreEachOnceWithTheirOverridesAndNearestChoices(t *testing.T) {
	_, sir, _ := installed(t)
	all, err := sir.Fields(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]Field{}
	var names []string
	for _, one := range all {
		found[one.Name] = one
		names = append(names, one.Name)
	}
	if len(found) != len(all) || !slices.IsSorted(names) {
		t.Error(names)
	}
	// The table's own record, a column that is not active and one another table defines.
	for _, name := range []string{"", "retired", "gone"} {
		if _, known := found[name]; known {
			t.Errorf("%q is listed", name)
		}
	}
	if found["severity"].Table != Table || found["state"].Default != "javascript:x()" {
		t.Errorf("%+v %+v", found["severity"], found["state"])
	}
	if closed := found["closed_at"]; !closed.ReadOnly || !closed.Mandatory {
		t.Errorf("%+v", closed)
	}
	// The security incident's own state choices replace the task's.
	labels := func(name string) (shown []string) {
		for _, one := range found[name].Choices {
			shown = append(shown, one.DependsOn+":"+one.Value+":"+one.Label)
		}
		return shown
	}
	if got := strings.Join(labels("state"), " "); got != ":10:Draft :16:Analysis :3:Closed" {
		t.Error(got)
	}
	if got := strings.Join(labels("contact_type"), " "); got != ":siem:SIEM :email:Email" {
		t.Error(got)
	}
	if got := labels("subcategory"); got[0] != "Phishing:35:Spear phishing" || len(got) != 4 {
		t.Error(got)
	}
}

func TestWhatCannotBeReadIsSaid(t *testing.T) {
	for _, table := range []string{"sys_db_object", "sys_dictionary", "sys_dictionary_override", "sys_choice"} {
		fake, sir, _ := installed(t)
		fake.Denied[table] = true
		if _, err := sir.Fields(ctx); !errs.Is(err, errs.API) || errs.HintOf(err) != servicenow.ACLHint {
			t.Errorf("%s: %v", table, err)
		}
	}
	fake, sir, _ := installed(t)
	fake.Denied[Table], fake.Denied["sys_user_grmember"], fake.Denied["sys_user"] = true, true, true
	if _, err := sir.OpenWith(ctx, "x"); !errs.Is(err, errs.API) {
		t.Error(err)
	}
	if _, err := sir.IsMember(ctx, snowfake.UserID, snowfake.GroupID); !errs.Is(err, errs.API) {
		t.Error(err)
	}
	if _, _, err := sir.Reference(ctx, "sys_user", "ana"); !errs.Is(err, errs.API) {
		t.Error(err)
	}
}

func TestSecurityIncidentsAreTheOpenOnesUnlessAll(t *testing.T) {
	_, sir, transport := installed(t)
	if found, err := sir.SecurityIncidents(ctx, Listing{}); err != nil || numbers(found) != "SIR0010001" {
		t.Error(found, err)
	}
	if found, err := sir.SecurityIncidents(ctx, Listing{All: true}); err != nil || numbers(found) != "SIR0010001,SIR0010002" {
		t.Error(found, err)
	}
	seen := transport.Seen()
	if query := lastQuery(transport); query != "ORDERBYDESCopened_at" || seen[len(seen)-1].URL.Query().Get("sysparm_display_value") != "true" {
		t.Error(query)
	}
}

func TestMineAndAQueryNarrowTheList(t *testing.T) {
	_, sir, transport := installed(t)
	if found, err := sir.SecurityIncidents(ctx, Listing{All: true, Mine: true, Query: "number=SIR0010002"}); err != nil || len(found) != 0 {
		t.Error(found, err)
	}
	if query := lastQuery(transport); query != "assigned_to=javascript:gs.getUserID()^number=SIR0010002^ORDERBYDESCopened_at" {
		t.Error(query)
	}
	if found, err := sir.SecurityIncidents(ctx, Listing{Query: "number=SIR0010001"}); err != nil || numbers(found) != "SIR0010001" {
		t.Error(found, err)
	}
}

func TestAQueryIsOneLine(t *testing.T) {
	_, sir, transport := installed(t)
	if _, err := sir.SecurityIncidents(ctx, Listing{Query: "a=1\nb=2"}); !errs.Is(err, errs.Input) || !strings.Contains(err.Error(), "one line") {
		t.Error(err)
	}
	if len(transport.Seen()) != 0 {
		t.Error("it was sent")
	}
}

func TestOpenWithFindsAnOpenOneByItsShortDescription(t *testing.T) {
	_, sir, _ := installed(t)
	if found, err := sir.OpenWith(ctx, "Port scan from the internet"); err != nil || found == nil || found.Number != "SIR0010001" {
		t.Error(found, err)
	}
	if found, err := sir.OpenWith(ctx, "Lost laptop"); err != nil || found != nil {
		t.Error("a closed one was found", found, err)
	}
	for _, text := range []string{"a^b", "javascript:gs.getUserID()"} {
		if _, err := sir.OpenWith(ctx, text); !errs.Is(err, errs.Input) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestAReferenceIsFoundBySysIDOrDisplayName(t *testing.T) {
	_, sir, transport := installed(t)
	if id, shown, err := sir.Reference(ctx, "sys_user_group", "Network"); err != nil || id != snowfake.OtherGroupID || shown != "Network" {
		t.Error(id, shown, err)
	}
	asked := len(transport.Seen())
	if id, shown, err := sir.Reference(ctx, "sys_user_group", snowfake.GroupID); err != nil || id != snowfake.GroupID || shown != "Security Incident Response" {
		t.Error(id, shown, err)
	}
	// What the table's records are shown by is asked once.
	if len(transport.Seen()) != asked+1 {
		t.Errorf("%d more requests", len(transport.Seen())-asked)
	}
	if display, err := sir.DisplayField(ctx, "sys_user_group"); err != nil || display != "name" {
		t.Error(display, err)
	}
}

func TestAPersonIsFoundByNameUserIDOrEmail(t *testing.T) {
	_, sir, _ := installed(t)
	for text, want := range map[string][2]string{
		"bob": {snowfake.BobID, "Bob Builder"}, "ana@corp.example": {snowfake.UserID, "Ana Analyst"}, "Bob Builder": {snowfake.BobID, "Bob Builder"},
	} {
		if id, shown, err := sir.Reference(ctx, "sys_user", text); err != nil || id != want[0] || shown != want[1] {
			t.Error(text, id, shown, err)
		}
	}
}

func TestAReferenceThatFindsNoneOrTwoIsRefused(t *testing.T) {
	_, sir, _ := installed(t)
	_, _, err := sir.Reference(ctx, "sys_user_group", "Nobody")
	if !errs.Is(err, errs.NotFound) || err.Error() != "no sys_user_group record is 'Nobody'" || errs.HintOf(err) != "give its name exactly, or its sys_id" {
		t.Error(err)
	}
	if _, _, err := sir.Reference(ctx, "sys_user_group", "Twins"); !errs.Is(err, errs.Ambiguous) || !strings.Contains(err.Error(), "more than one") {
		t.Error(err)
	}
}

// Someone with no email would answer to an empty name: an empty shell variable, say.
func TestAnEmptyNameFindsNobody(t *testing.T) {
	fake, sir, _ := installed(t)
	fake.Tables["sys_user"] = append(fake.Tables["sys_user"], snowfake.UserRecord(snowfake.Row{
		"sys_id": strings.Repeat("5", 32), "user_name": "svc-scanner", "name": "Scanner", "email": ""}))
	for _, text := range []string{"", "  "} {
		if id, _, err := sir.Reference(ctx, "sys_user", text); !errs.Is(err, errs.NotFound) {
			t.Errorf("%q found %s: %v", text, id, err)
		}
	}
}

func TestATableWithNoDisplayFieldIsShownByName(t *testing.T) {
	fake, sir, _ := installed(t)
	fake.Tables["sys_db_object"] = append(fake.Tables["sys_db_object"], snowfake.Row{"name": "cmn_location", "super_class.name": ""})
	if display, err := sir.DisplayField(ctx, "cmn_location"); err != nil || display != "name" {
		t.Error(display, err)
	}
}

func TestTheNearestTablesDisplayFieldIsUsed(t *testing.T) {
	_, sir, _ := installed(t)
	if display, err := sir.DisplayField(ctx, Table); err != nil || display != "number" {
		t.Error(display, err)
	}
	rows := []servicenow.Record{{"name": "task", "element": "number"}, {"name": Table, "element": "title"}, {"name": Table, "element": "code"},
		{"name": "elsewhere", "element": "a"}, {"name": Table, "element": ""}}
	if name := nearestName(rows, []string{Table, "task"}); name != "code" {
		t.Error(name)
	}
}

func TestMembershipIsReadFromTheGroupMembers(t *testing.T) {
	_, sir, _ := installed(t)
	for user, want := range map[string]bool{snowfake.UserID: true, snowfake.BobID: false} {
		if member, err := sir.IsMember(ctx, user, snowfake.GroupID); err != nil || member != want {
			t.Error(user, member, err)
		}
	}
}

func TestCreateReturnsTheNewSecurityIncident(t *testing.T) {
	_, sir, _ := installed(t)
	made, err := sir.Create(ctx, map[string]string{"short_description": "Phish"})
	if err != nil || made.Number != "SIR0010003" || made.ShortDescription != "Phish" || !made.Active {
		t.Error(made, err)
	}
}

func TestANewSecurityIncidentWithoutASysIDIsAnError(t *testing.T) {
	sir, _ := client(t, func(*http.Request) httpfake.Reply {
		return httpfake.Status(201, map[string]any{"result": map[string]any{"number": "SIR1"}})
	})
	if _, err := sir.Create(ctx, map[string]string{"short_description": "Phish"}); !errs.Is(err, errs.API) || !strings.Contains(err.Error(), "without a sys_id") {
		t.Error(err)
	}
}

func TestASysIDIs32HexadecimalDigits(t *testing.T) {
	if !IsSysID(snowfake.GroupID) || IsSysID("Network") || IsSysID(strings.ToUpper(snowfake.GroupID)) || IsSysID(snowfake.GroupID+"\n") {
		t.Error("sys_id")
	}
}

func TestTheTableIsTheOneTheInstanceFeatureLooksFor(t *testing.T) {
	if Table != instance.SIRTable {
		t.Error(Table)
	}
}

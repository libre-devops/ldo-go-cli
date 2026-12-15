package incidents

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/graphfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

var now = time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)

func client(t *testing.T, handler httpfake.Handler) (*Client, *httpfake.Transport) {
	t.Helper()
	httpClient, transport := httpfake.Client(handler)
	built, err := New(microsoft.API{Tokens: &tokenfake.Provider{}, TenantID: "t", Cloud: microsoft.Public, HTTPClient: httpClient})
	if err != nil {
		t.Fatal(err)
	}
	return built, transport
}

func queue() httpfake.Handler {
	return httpfake.Routes(httpfake.Route{Match: "GET /v1.0/security/incidents", Reply: httpfake.JSON(graphfake.Page(
		graphfake.Incident("1", "medium", "active", now.Add(-time.Hour), graphfake.IncidentAlert("a1", "microsoftSentinel")),
		graphfake.Incident("2", "high", "inProgress", now.Add(-3*time.Hour), graphfake.IncidentAlert("a2", "microsoftDefenderForEndpoint")),
		graphfake.Incident("3", "high", "resolved", now.Add(-2*time.Hour)),
	))})
}

func TestTheFilterIsSentAndSourcesAreFilteredHere(t *testing.T) {
	c, transport := client(t, queue())
	found, err := c.Incidents(context.Background(), Query{Start: now.Add(-24 * time.Hour), End: now, Statuses: OpenStatuses,
		Severities: []string{"high"}, Sources: []string{"microsoftSentinel"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Incidents) != 1 || found.Incidents[0].ID != "1" {
		t.Errorf("%+v", found)
	}
	query := transport.Seen()[0].URL.Query()
	want := "createdDateTime ge 2026-09-23T12:00:00Z and createdDateTime lt 2026-09-24T12:00:00Z and " +
		"(status eq 'active' or status eq 'inProgress' or status eq 'awaitingAction') and severity eq 'high'"
	if query.Get("$filter") != want || query.Get("$expand") != "alerts" || query.Get("$top") != "50" {
		t.Errorf("%v", query)
	}
}

func TestOrderAndSummary(t *testing.T) {
	c, _ := client(t, queue())
	found, err := c.Incidents(context.Background(), Query{By: "lastUpdateDateTime"})
	if err != nil {
		t.Fatal(err)
	}
	severe := MostSevere(found.Incidents)
	if severe[0].ID != "3" || severe[1].ID != "2" || severe[2].ID != "1" {
		t.Errorf("%v %v %v", severe[0].ID, severe[1].ID, severe[2].ID)
	}
	if newest := Newest(found.Incidents); newest[0].ID != "1" {
		t.Error(newest[0].ID)
	}
	summary := Summarise(found.Incidents)
	if summary.Total != 3 || summary.BySeverity[0] != (Count{"high", 2}) || summary.BySource[0].Name != "Sentinel" || len(summary.ByStatus) != 3 {
		t.Errorf("%+v", summary)
	}
	incident := found.Incidents[0]
	if !incident.Open() || incident.Devices()[0] != "web01.corp.example" || incident.Users()[0] != "ana" || incident.Tags[0] != "patching" {
		t.Errorf("%+v", incident)
	}
}

func TestBadQueriesAndIDs(t *testing.T) {
	c, _ := client(t, queue())
	if _, err := c.Incidents(context.Background(), Query{By: "closedDateTime"}); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
	if _, err := c.Incidents(context.Background(), Query{Statuses: []string{"done"}}); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
	if _, err := c.Incident(context.Background(), "12; drop", true); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
	if _, err := SeveritiesFrom("severe"); !errs.Is(err, errs.Input) {
		t.Errorf("%v", err)
	}
	if found, _ := SeveritiesFrom("Medium"); strings.Join(found, ",") != "high,medium" {
		t.Error(found)
	}
}

func TestOneIncidentAndARefusal(t *testing.T) {
	c, _ := client(t, httpfake.Routes(
		httpfake.Route{Match: "GET /v1.0/security/incidents/7", Reply: httpfake.JSON(graphfake.Incident("7", "low", "active", now))},
		httpfake.Route{Match: "GET /v1.0/security/incidents/8", Reply: httpfake.GraphError(403, "Forbidden", "no")},
		httpfake.Route{Match: "GET /v1.0/security/incidents/9", Reply: httpfake.GraphError(403, "Forbidden", "tenant is suspended")},
	))
	if incident, err := c.Incident(context.Background(), " 7 ", true); err != nil || incident.ID != "7" {
		t.Errorf("%+v %v", incident, err)
	}
	if _, err := c.Incident(context.Background(), "6", true); !errs.Is(err, errs.NotFound) {
		t.Errorf("%v", err)
	}
	if _, err := c.Incident(context.Background(), "8", true); errs.HintOf(err) != ScopeHint {
		t.Errorf("%v", err)
	}
	if _, err := c.Incident(context.Background(), "9", true); errs.HintOf(err) == ScopeHint {
		t.Errorf("%v", err)
	}
}

func TestTheGuardStopsARunawayListing(t *testing.T) {
	page := 0
	c, _ := client(t, func(r *http.Request) httpfake.Reply {
		page++
		var items []map[string]any
		for index := range PageSize {
			items = append(items, graphfake.Incident(string(rune('a'+index%26)), "low", "active", now))
		}
		body := graphfake.Page(items...)
		body["@odata.nextLink"] = "https://graph.microsoft.com/v1.0/security/incidents?$skiptoken=" + string(rune('a'+page%26))
		return httpfake.JSON(body)
	})
	found, err := c.Incidents(context.Background(), Query{})
	if err != nil || !found.Truncated || len(found.Incidents) != MaxIncidents {
		t.Errorf("%d %v %v", len(found.Incidents), found.Truncated, err)
	}
}

// queued is a client for a queue of incidents that can be read and changed.
func queued(t *testing.T, records ...map[string]any) (*Client, *graphfake.IncidentQueue, *httpfake.Transport) {
	t.Helper()
	queue := graphfake.NewIncidentQueue(t, records...)
	built, transport := client(t, queue.Handler)
	return built, queue, transport
}

// read is one incident as the client reads it, with its alerts.
func read(t *testing.T, c *Client, id string) Incident {
	t.Helper()
	incident, err := c.Incident(context.Background(), id, true)
	if err != nil {
		t.Fatal(err)
	}
	return incident
}

// sent is the changes a queue was asked for, as "PATCH 5 {...}" each.
func sent(queue *graphfake.IncidentQueue) []string {
	found := []string{}
	for _, change := range queue.Sent() {
		found = append(found, change.Method+" "+change.ID+" "+change.Body)
	}
	return found
}

func TestAnIncidentCarriesWhatChangingItReads(t *testing.T) {
	found := IncidentFrom(graphfake.NewIncident(5, props{"customTags": []any{"pci"}, "systemTags": []any{"Ransomware"},
		"resolvingComment": "a drill", "comments": []any{props{"comment": "seen it"}, props{"comment": "and again"}},
		"redirectIncidentId": "9"}))
	if !slices.Equal(found.Tags, []string{"pci", "Ransomware"}) || !slices.Equal(found.CustomTags, []string{"pci"}) {
		t.Errorf("tags %v, custom tags %v", found.Tags, found.CustomTags)
	}
	if found.ResolvingComment != "a drill" || !slices.Equal(found.Comments, []string{"seen it", "and again"}) || found.RedirectedTo != "9" {
		t.Errorf("%+v", found)
	}
	bare := IncidentFrom(props{"id": "6"})
	if len(bare.CustomTags) != 0 || bare.ResolvingComment != "" || len(bare.Comments) != 0 || bare.RedirectedTo != "" {
		t.Errorf("%+v", bare)
	}
}

func TestOnlyANumberIsAnIncidentID(t *testing.T) {
	for _, given := range []string{"INC-7", "7/alerts", "", "\u00b2", "7 8", "-7", "7.0", "7\n8", "\u0667", "+7", "0x7"} {
		c, _, transport := queued(t, graphfake.NewIncident(7, nil))
		_, err := c.Incident(context.Background(), given, true)
		refusal(t, err, "is not an incident id")
		if len(transport.Seen()) != 0 {
			t.Errorf("%q was asked for: %v", given, transport.Paths())
		}
	}
	c, _, _ := queued(t, graphfake.NewIncident(7, nil))
	_, err := c.Incident(context.Background(), "INC-7", true)
	if err.Error() != "'INC-7' is not an incident id (they are numbers)" {
		t.Errorf("said %q", err)
	}
}

func TestAnIncidentIDIsWrittenOneWay(t *testing.T) {
	c, _, transport := queued(t, graphfake.NewIncident(7, nil))
	incident, err := c.Incident(context.Background(), "007", false)
	if err != nil || incident.ID != "7" {
		t.Fatalf("%+v %v", incident, err)
	}
	if path := transport.Seen()[0].Path(); path != "/v1.0/security/incidents/7" {
		t.Errorf("asked for %s", path)
	}
	// A number longer than any whole number Go holds is still one, and so is none at all.
	if _, err := c.Incident(context.Background(), "000000000000000000000000000007", false); err != nil {
		t.Error(err)
	}
	if nought, err := incidentID(" 000 "); err != nil || nought != "0" {
		t.Errorf("%q %v", nought, err)
	}
	if _, err := c.Incident(context.Background(), "99999999999999999999999999", false); !errs.Is(err, errs.NotFound) ||
		err.Error() != "no incident 99999999999999999999999999" {
		t.Errorf("%v", err)
	}
}

func TestAnIncidentIsReadWithoutItsAlertsWhenOnlyItIsWanted(t *testing.T) {
	c, _, transport := queued(t, graphfake.NewIncident(5, nil))
	if alone, err := c.Incident(context.Background(), " 5 ", false); err != nil || alone.ID != "5" {
		t.Fatalf("%+v %v", alone, err)
	}
	if read(t, c, "5").ID != "5" {
		t.Fatal("not incident 5")
	}
	seen := transport.Seen()
	if seen[0].URL.RawQuery != "" || seen[1].URL.Query().Encode() != "%24expand=alerts" {
		t.Errorf("asked %q then %q", seen[0].URL.RawQuery, seen[1].URL.RawQuery)
	}
	if seen[0].Path() != "/v1.0/security/incidents/5" {
		t.Errorf("asked for %s", seen[0].Path())
	}
}

func TestAChangeIsOnePatchThenTheComment(t *testing.T) {
	c, queue, transport := queued(t, graphfake.NewIncident(5, nil))
	asked := Asked{Status: new("inProgress"), AssignedTo: new("ana@corp.example"), Comment: new("mine")}
	if err := c.Change(context.Background(), planned(t, read(t, c, "5"), asked)); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`PATCH 5 {"assignedTo":"ana@corp.example","status":"inProgress"}`,
		`POST 5 {"@odata.type":"microsoft.graph.security.alertComment","comment":"mine"}`,
	}
	if got := sent(queue); !slices.Equal(got, want) {
		t.Errorf("sent %q", got)
	}
	if got := transport.Paths()[1:]; !slices.Equal(got, []string{"PATCH /v1.0/security/incidents/5", "POST /v1.0/security/incidents/5/comments"}) {
		t.Errorf("asked %q", got)
	}
	sameChanges(t, planned(t, read(t, c, "5"), asked))
}

func TestOnlyWhatAPlanHoldsIsSent(t *testing.T) {
	c, queue, _ := queued(t, graphfake.NewIncident(5, nil), graphfake.NewIncident(6, nil))
	if err := c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Comment: new("mine")})); err != nil {
		t.Fatal(err)
	}
	if err := c.Change(context.Background(), planned(t, read(t, c, "6"), Asked{Status: new("active")})); err != nil {
		t.Fatal(err)
	}
	if got := sent(queue); len(got) != 1 || !strings.HasPrefix(got[0], "POST 5 ") {
		t.Errorf("sent %q", got)
	}
}

func TestAnAnswerWithNoBodyIsAChangeMade(t *testing.T) {
	c, transport := client(t, func(request *http.Request) httpfake.Reply {
		if request.Method == http.MethodGet {
			return httpfake.JSON(graphfake.NewIncident(5, nil))
		}
		return httpfake.Reply{Status: http.StatusNoContent}
	})
	if err := c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Status: new("inProgress"), Comment: new("mine")})); err != nil {
		t.Fatal(err)
	}
	var methods []string
	for _, seen := range transport.Seen() {
		methods = append(methods, seen.Method)
	}
	if !slices.Equal(methods, []string{"GET", "PATCH", "POST"}) {
		t.Errorf("asked %v", methods)
	}
}

// Sent again after a 503 or a timeout, a comment that was added the first time is there
// twice. A second run adds it only if it is not there by then.
func TestACommentIsSentOnceWhenTheServiceAnswersWithAnError(t *testing.T) {
	var asked []string
	c, _ := client(t, func(request *http.Request) httpfake.Reply {
		asked = append(asked, request.Method)
		if request.Method == http.MethodGet {
			return httpfake.JSON(graphfake.NewIncident(5, nil))
		}
		return httpfake.GraphError(http.StatusServiceUnavailable, "ServiceUnavailable", "try later")
	})
	err := c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Comment: new("mine")}))
	if found := errs.As(err); found == nil || found.Kind != errs.API || found.Status != 503 {
		t.Fatalf("error %v", err)
	}
	if !slices.Equal(asked, []string{"GET", "POST"}) {
		t.Errorf("asked %v", asked)
	}
}

func TestACommentIsSentOnceWhenThereIsNoAnswer(t *testing.T) {
	var asked []string
	c, _ := client(t, func(request *http.Request) httpfake.Reply {
		asked = append(asked, request.Method)
		if request.Method == http.MethodGet {
			return httpfake.JSON(graphfake.NewIncident(5, nil))
		}
		return httpfake.Reply{Err: timedOut{}}
	})
	err := c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Comment: new("mine")}))
	if !errs.Is(err, errs.API) || errs.HintOf(err) != "it was not sent again, in case it was taken: look before repeating it" {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
	if !slices.Equal(asked, []string{"GET", "POST"}) {
		t.Errorf("asked %v", asked)
	}
}

// timedOut is a request that got no answer in time.
type timedOut struct{}

func (timedOut) Error() string   { return "i/o timeout" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

func TestAChangeRefusedSaysWhatChangingNeeds(t *testing.T) {
	c, queue, _ := queued(t, graphfake.NewIncident(5, nil))
	queue.Refuse["5"] = httpfake.GraphError(403, "Forbidden", "no")
	err := c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Status: new("inProgress")}))
	if !errs.Is(err, errs.API) || errs.HintOf(err) != WriteHint {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
	contains := func(text string) {
		if !strings.Contains(WriteHint, text) {
			t.Errorf("the hint does not name %s", text)
		}
	}
	contains("SecurityIncident.ReadWrite.All")
	contains("Security Operator")
	// A comment refused says so too.
	err = c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Comment: new("mine")}))
	if errs.HintOf(err) != WriteHint {
		t.Errorf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestAChangeThatFailsOtherwiseKeepsItsOwnError(t *testing.T) {
	c, queue, _ := queued(t, graphfake.NewIncident(5, nil))
	queue.Refuse["5"] = httpfake.GraphError(500, "Broken", "try later")
	err := c.Change(context.Background(), planned(t, read(t, c, "5"), Asked{Comment: new("mine")}))
	if found := errs.As(err); found == nil || found.Status != 500 || found.Hint == WriteHint {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestAPlanForSomethingThatIsNotAnIncidentIsNotSent(t *testing.T) {
	c, queue, transport := queued(t, graphfake.NewIncident(5, nil))
	plan := planned(t, IncidentFrom(graphfake.NewIncident(5, props{"id": "5/../6"})), Asked{Comment: new("mine"), Status: new("inProgress")})
	refusal(t, c.Change(context.Background(), plan), "is not an incident id")
	if len(queue.Sent()) != 0 || len(transport.Seen()) != 0 {
		t.Errorf("sent %v", transport.Paths())
	}
}

func TestAPlanWithNothingInItSendsNothing(t *testing.T) {
	c, queue, transport := queued(t, graphfake.NewIncident(5, nil))
	if err := c.Change(context.Background(), Plan{Incident: IncidentFrom(graphfake.NewIncident(5, nil))}); err != nil {
		t.Fatal(err)
	}
	if len(queue.Sent()) != 0 || len(transport.Seen()) != 0 {
		t.Errorf("sent %v", transport.Paths())
	}
}

func TestTheSignedInUserIsWhoMeIs(t *testing.T) {
	c, _, transport := queued(t)
	name, err := c.SignedInUser(context.Background())
	if err != nil || name != "ana@corp.example" {
		t.Fatalf("%q %v", name, err)
	}
	if seen := transport.Seen()[0]; seen.Path() != "/v1.0/me" || seen.URL.Query().Encode() != "%24select=userPrincipalName" {
		t.Errorf("asked %s", seen.URL)
	}
}

func TestAnAppIsNobodyToAssignAnIncidentTo(t *testing.T) {
	for name, reply := range map[string]httpfake.Reply{
		"an app":  httpfake.GraphError(400, "BadRequest", "/me needs a user"),
		"nobody":  httpfake.GraphError(404, "NotFound", "no"),
		"no name": httpfake.JSON(map[string]any{"userPrincipalName": nil}),
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := client(t, func(*http.Request) httpfake.Reply { return reply })
			_, err := c.SignedInUser(context.Background())
			if !errs.Is(err, errs.Config) || !strings.Contains(err.Error(), "signs in as an app") || errs.HintOf(err) != "name the owner with --to" {
				t.Errorf("error %v, hint %q", err, errs.HintOf(err))
			}
		})
	}
}

func TestBeingRefusedWhoMeIsExplainsTheScope(t *testing.T) {
	c, _ := client(t, func(*http.Request) httpfake.Reply { return httpfake.GraphError(403, "Forbidden", "no") })
	_, err := c.SignedInUser(context.Background())
	if !errs.Is(err, errs.API) || errs.HintOf(err) != ScopeHint {
		t.Errorf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestChangingIncidentsIsARequirementOfItsOwn(t *testing.T) {
	var changing []microsoft.Requirement
	for _, requirement := range Requirements {
		if requirement.Feature == "xdr incidents changed" {
			changing = append(changing, requirement)
		}
	}
	if len(changing) != 1 || changing[0].Resource != "graph" || len(changing[0].AllOf) != 1 ||
		!slices.Equal(changing[0].AllOf[0], []string{"SecurityIncident.ReadWrite.All"}) {
		t.Errorf("%+v", Requirements)
	}
}

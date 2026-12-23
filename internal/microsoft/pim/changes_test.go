package pim

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/changes"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/pimfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// Planning the request that activates or deactivates a role, and carrying plans out.

var (
	why = Asked{Reason: "Reviewing sign-in logs"}
	off = Asked{Deactivate: true}
)

// standingOf is how the one role each test is about stands, read as the clients read it.
func standingOf(t *testing.T, area string, activating bool, access string, listings ...listing) Standing {
	t.Helper()
	graph, azure, _ := pimClients(t, listings...)
	ctx := context.Background()
	var found []Standing
	var err error
	switch area {
	case "azure":
		found, err = azure.Standings(ctx, []string{"Owner"}, pimfake.Scope, activating)
	case "groups":
		found, err = graph.GroupStandings(ctx, []string{pimfake.Group}, access, activating)
	default:
		found, err = graph.RoleStandings(ctx, []string{"Global Reader"}, nil, activating)
	}
	if err != nil {
		t.Fatal(err)
	}
	return found[0]
}

// planAt is the plan for the role a test is about, for me at now.
func planAt(t *testing.T, asked Asked, area string, now time.Time, me string, listings ...listing) (Plan, error) {
	t.Helper()
	one := standingOf(t, area, !asked.Deactivate, "member", listings...)
	return PlanChange(one, asked, me, now)
}

// planFor is the plan for the role a test is about, for the fake's user at its time.
func planFor(t *testing.T, asked Asked, area string, listings ...listing) (Plan, error) {
	t.Helper()
	return planAt(t, asked, area, pimfake.Now, pimfake.Me, listings...)
}

// planned is a plan that can be made.
func planned(t *testing.T, asked Asked, area string, listings ...listing) Plan {
	t.Helper()
	found, err := planFor(t, asked, area, listings...)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// lasting is a request's schedule: from the fake's time, for span.
func lasting(span, kind string) map[string]any {
	return map[string]any{"startDateTime": "2026-09-24T10:00:00Z", "expiration": map[string]any{"type": kind, "duration": span}}
}

// lasts is asked for a duration.
func lasts(asked Asked, span time.Duration) Asked {
	asked.Duration = &span
	return asked
}

// under is asked under a ticket, in a system when one is named.
func under(asked Asked, ticket, system string) Asked {
	asked.Ticket, asked.TicketSystem = ticket, system
	return asked
}

// results are what became of each outcome, in order.
func results(outcomes []Outcome) []string {
	found := make([]string, len(outcomes))
	for index, outcome := range outcomes {
		found[index] = outcome.Result
	}
	return found
}

// equal fails the test unless got is want.
func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// How long.

func TestADurationIsReadAsPeopleGiveItOrAsTheSettingsShowIt(t *testing.T) {
	cases := map[string]time.Duration{
		"8h": 480 * time.Minute, " 30m ": 30 * time.Minute, "1h30m": 90 * time.Minute, "1h 30m": 90 * time.Minute,
		"PT8H": 480 * time.Minute, "pt90m": 90 * time.Minute, "PT1H30M": 90 * time.Minute, "P1D": 1440 * time.Minute,
		"90s": 90 * time.Second,
	}
	for text, want := range cases {
		t.Run(text, func(t *testing.T) {
			got, err := Duration(text)
			if err != nil || got != want {
				t.Fatalf("read as %v, error %v, want %v", got, err, want)
			}
		})
	}
}

func TestADurationThatIsNotOneIsRefused(t *testing.T) {
	for _, text := range []string{"8", " 30 ", "soon", "P", "PT", "0h", "8 hours", ""} {
		t.Run(text, func(t *testing.T) {
			if _, err := Duration(text); !errs.Is(err, errs.Input) {
				t.Fatalf("error %v, want an input error", err)
			}
		})
	}
}

func TestABareNumberIsRefusedForItsUnitNotReadAsSeconds(t *testing.T) {
	_, err := Duration("8")
	refused(t, err, errs.Input, "'8' has no unit")
	hinted(t, err, "use e.g. 8h, 30m or 1h30m")
}

// What is asked.

func TestWhatIsAskedIsTrimmed(t *testing.T) {
	got, err := Check(Asked{Reason: "  On call  ", Ticket: " CHG7 ", TicketSystem: " ServiceNow "})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, Asked{Reason: "On call", Ticket: "CHG7", TicketSystem: "ServiceNow"})
}

func TestWhatCannotBeAskedIsRefused(t *testing.T) {
	cases := []struct {
		name    string
		asked   Asked
		message string
	}{
		{"no reason", Asked{}, "an activation says why"},
		{"a blank reason", Asked{Reason: "   "}, "an activation says why"},
		{"two lines", Asked{Reason: "one\ntwo"}, "a reason is one line of text"},
		{"a tab in a ticket", Asked{Reason: "x", Ticket: "a\tb"}, "a ticket's number is one line of text"},
		{"a control in a system", Asked{Reason: "x", Ticket: "1", TicketSystem: "a\x00b"}, "a ticket system's name is one"},
		{"a system alone", Asked{Reason: "x", TicketSystem: "ServiceNow"}, "only with the ticket's number"},
		{"seconds over", lasts(Asked{Reason: "x"}, 90*time.Second), "whole minutes"},
		{"under a minute", lasts(Asked{Reason: "x"}, 30*time.Second), "whole minutes"},
		{"no time", lasts(Asked{Reason: "x"}, 0), "whole minutes"},
		{"less than none", lasts(Asked{Reason: "x"}, -5*time.Minute), "whole minutes"},
		{"a reason to stop", Asked{Deactivate: true, Reason: "x"}, "only an activation takes"},
		{"a time to stop", lasts(Asked{Deactivate: true}, time.Hour), "only an activation takes"},
		{"a ticket to stop", Asked{Deactivate: true, Ticket: "CHG7"}, "only an activation takes"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := Check(test.asked)
			refused(t, err, errs.Input, test.message)
		})
	}
}

func TestADeactivationAndAOneMinuteActivationCanBeAsked(t *testing.T) {
	got, err := Check(off)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, off)
	short := lasts(Asked{Reason: "x"}, time.Minute)
	got, err = Check(short)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got, short)
}

// Who is signed in.

// decoded is a delegated Graph token's claims, with more over them, as the decoder reads
// them.
func decoded(t *testing.T, more map[string]any) microsoft.DecodedToken {
	t.Helper()
	claims := map[string]any{
		"aud": "https://graph.microsoft.com", "tid": "11111111-1111-1111-1111-111111111111",
		"upn": "analyst@corp.example", "scp": "Device.Read.All GroupMember.Read.All",
	}
	for name, value := range more {
		claims[name] = value
	}
	token, err := microsoft.DecodeToken(tokenfake.JWT(claims))
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestThePrincipalIsTheObjectIDOfWhoeverTheTokenIsFor(t *testing.T) {
	got, err := Principal(decoded(t, map[string]any{"oid": pimfake.Me}))
	if err != nil || got != pimfake.Me {
		t.Fatalf("principal %q, error %v", got, err)
	}
	got, err = Principal(decoded(t, map[string]any{"oid": " ABCDEF12-3456-7890-ABCD-EF1234567890 "}))
	if err != nil || got != "abcdef12-3456-7890-abcd-ef1234567890" {
		t.Fatalf("principal %q, error %v", got, err)
	}
}

func TestATokenThatIsNobodysToActivateRolesWithIsRefused(t *testing.T) {
	cases := []struct {
		name    string
		claims  map[string]any
		message string
	}{
		{"an app by its type", map[string]any{"oid": pimfake.Me, "idtyp": "app"}, "signs in as an app"},
		{"an app by its roles", map[string]any{"oid": pimfake.Me, "scp": nil, "roles": []any{"Directory.Read.All"}}, "signs in as an app"},
		{"no id", map[string]any{}, "does not say who it is for"},
		{"a name", map[string]any{"oid": "ana@corp.example"}, "does not say who it is for"},
		{"a number", map[string]any{"oid": 7}, "does not say who it is for"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := Principal(decoded(t, test.claims))
			refused(t, err, errs.Config, test.message)
			hinted(t, err, "use a profile that signs in as you")
		})
	}
}

// Activating.

func TestAnEntraRoleIsActivatedAsTheReferenceShows(t *testing.T) {
	found := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()))
	equal(t, found.Changes, []changes.Change{
		{Field: "state", Before: "eligible", After: "active"},
		{Field: "duration", Before: nil, After: "PT8H"},
	})
	equal(t, found.Body, map[string]any{
		"action": "selfActivate", "principalId": pimfake.Me, "roleDefinitionId": pimfake.Reader,
		"directoryScopeId": "/", "justification": "Reviewing sign-in logs",
		"scheduleInfo": lasting("PT8H", "AfterDuration"),
	})
	if found.Problem != "" || len(found.Notes) != 0 {
		t.Fatalf("problem %q, notes %v", found.Problem, found.Notes)
	}
}

func TestAGroupIsActivatedAsTheReferenceShows(t *testing.T) {
	found := planned(t, why, "groups", listed("eligible_groups", pimfake.GroupAccess()))
	equal(t, found.Body, map[string]any{
		"accessId": "member", "principalId": pimfake.Me, "groupId": pimfake.Group, "action": "selfActivate",
		"justification": "Reviewing sign-in logs", "scheduleInfo": lasting("PT8H", "afterDuration"),
	})
}

func TestOwnershipOfAGroupIsAskedForAsOwner(t *testing.T) {
	one := standingOf(t, "groups", true, "owner", listed("eligible_groups", pimfake.GroupAccessOf(pimfake.Group, "owner")))
	found, err := PlanChange(one, why, pimfake.Me, pimfake.Now)
	if err != nil || found.Body["accessId"] != "owner" {
		t.Fatalf("body %v, error %v", found.Body, err)
	}
}

func TestAnAzureRoleIsActivatedAsTheReferenceShows(t *testing.T) {
	found := planned(t, why, "azure", listed("eligible_azure", pimfake.AzureRole()))
	equal(t, found.Body, map[string]any{"properties": map[string]any{
		"principalId": pimfake.Me, "roleDefinitionId": pimfake.Owner, "requestType": "SelfActivate",
		"linkedRoleEligibilityScheduleId": pimfake.Eligibility, "justification": "Reviewing sign-in logs",
		"scheduleInfo": lasting("PT8H", "AfterDuration"),
	}})
}

// properties are what an Azure request's body holds.
func properties(t *testing.T, found Plan) map[string]any {
	t.Helper()
	held, ok := found.Body["properties"].(map[string]any)
	if !ok {
		t.Fatalf("the body has no properties: %v", found.Body)
	}
	return held
}

func TestAnEligibilityGivenWithAConditionIsActivatedWithIt(t *testing.T) {
	role := pimfake.AzureRole(pimfake.Fields{"condition": "@Resource[x] StringEquals 'y'", "conditionVersion": "2.0"})
	held := properties(t, planned(t, why, "azure", listed("eligible_azure", role)))
	if held["condition"] != "@Resource[x] StringEquals 'y'" || held["conditionVersion"] != "2.0" {
		t.Fatalf("properties %v", held)
	}
}

func TestAnEligibilityNamedByItsIDAloneIsLinkedByIt(t *testing.T) {
	role := pimfake.AzureRole(pimfake.Fields{"roleEligibilityScheduleId": strings.ToUpper(pimfake.Eligibility)})
	held := properties(t, planned(t, why, "azure", listed("eligible_azure", role)))
	if held["linkedRoleEligibilityScheduleId"] != pimfake.Eligibility {
		t.Fatalf("properties %v", held)
	}
}

func TestAnAzureRoleThatDoesNotSayItsEligibilityCannotBeAskedFor(t *testing.T) {
	for _, given := range []string{"", "not-an-id", "/subscriptions/x/resourceGroups/rg"} {
		t.Run(given, func(t *testing.T) {
			role := pimfake.AzureRole(pimfake.Fields{"roleEligibilityScheduleId": given})
			_, err := planFor(t, why, "azure", listed("eligible_azure", role))
			refused(t, err, errs.API, "did not say which eligibility Owner comes from")
		})
	}
}

func TestATicketGoesWithTheRequest(t *testing.T) {
	cases := []struct {
		name  string
		asked Asked
		info  map[string]any
	}{
		{"a number", under(why, "CHG7", ""), map[string]any{"ticketNumber": "CHG7"}},
		{"a number and its system", under(why, "CHG7", "ServiceNow"), map[string]any{"ticketNumber": "CHG7", "ticketSystem": "ServiceNow"}},
	}
	all := []listing{
		listed("eligible_entra", pimfake.EntraRole()),
		listed("eligible_groups", pimfake.GroupAccess()),
		listed("eligible_azure", pimfake.AzureRole()),
	}
	for _, area := range []string{"entra", "groups", "azure"} {
		for _, test := range cases {
			t.Run(area+" "+test.name, func(t *testing.T) {
				body := planned(t, test.asked, area, all...).Body
				if held, nested := body["properties"].(map[string]any); nested {
					body = held
				}
				equal(t, body["ticketInfo"], any(test.info))
			})
		}
	}
}

func TestNoTicketSendsNone(t *testing.T) {
	if _, sent := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole())).Body["ticketInfo"]; sent {
		t.Fatal("a ticket was sent")
	}
}

// lastsFor is how long a plan's request says the role is active for.
func lastsFor(t *testing.T, found Plan) any {
	t.Helper()
	schedule, _ := found.Body["scheduleInfo"].(map[string]any)
	expiration, _ := schedule["expiration"].(map[string]any)
	return expiration["duration"]
}

func TestARoleIsActiveForAsLongAsAskedWithinItsLongest(t *testing.T) {
	cases := map[string]time.Duration{"PT2H": 2 * time.Hour, "PT1H30M": 90 * time.Minute, "PT30M": 30 * time.Minute, "PT8H": 8 * time.Hour}
	for written, span := range cases {
		t.Run(written, func(t *testing.T) {
			found := planned(t, lasts(why, span), "entra", listed("eligible_entra", pimfake.EntraRole()))
			equal(t, found.Changes[1], changes.Change{Field: "duration", Before: nil, After: written})
			if lastsFor(t, found) != written {
				t.Fatalf("the request says %v", lastsFor(t, found))
			}
		})
	}
}

func TestLongerThanTheRoleAllowsIsRefusedBeforeAnythingIsSent(t *testing.T) {
	_, err := planFor(t, lasts(why, 8*time.Hour+time.Minute), "entra", listed("eligible_entra", pimfake.EntraRole()))
	refused(t, err, errs.Input, "Global Reader can be active for 8h at most")
	if !strings.Contains(errs.HintOf(err), "--for") {
		t.Fatalf("hint %q", errs.HintOf(err))
	}
}

func TestTheLongestARoleAllowsInDaysIsSentInHours(t *testing.T) {
	found := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()),
		ruled("entra", pimfake.RulesOf("P1D", []string{"Justification"}, false)))
	if found.Changes[1].After != "PT24H" {
		t.Fatalf("duration %v", found.Changes[1].After)
	}
}

func TestSettingsThatDoNotSayHowLongNeedItSaid(t *testing.T) {
	for _, longest := range []string{"", "PT", "P", "soon"} {
		t.Run(longest, func(t *testing.T) {
			all := []listing{listed("eligible_entra", pimfake.EntraRole()),
				ruled("entra", pimfake.RulesOf(longest, []string{"Justification"}, false))}
			_, err := planFor(t, why, "entra", all...)
			refused(t, err, errs.Input, "do not say how long")
			hinted(t, err, "say how long with --for")
			found := planned(t, lasts(why, 30*time.Hour), "entra", all...)
			if found.Changes[1].After != "PT30H" {
				t.Fatalf("duration %v", found.Changes[1].After)
			}
		})
	}
}

func TestARoleThatWantsATicketIsNotAskedForWithoutOne(t *testing.T) {
	all := []listing{listed("eligible_entra", pimfake.EntraRole()),
		ruled("entra", pimfake.RulesOf("PT8H", []string{"Justification", "Ticketing"}, false))}
	_, err := planFor(t, why, "entra", all...)
	refused(t, err, errs.Input, "Global Reader wants a ticket")
	hinted(t, err, "give its number with --ticket")
	if len(planned(t, under(why, "CHG7", ""), "entra", all...).Changes) == 0 {
		t.Fatal("nothing was planned with the ticket given")
	}
}

func TestARoleActiveAlreadyIsLeftAloneWhateverItsSettingsAsk(t *testing.T) {
	found := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()),
		listed("active_entra", pimfake.Activated(pimfake.EntraRole())),
		ruled("entra", pimfake.RulesOf("PT8H", []string{"Ticketing"}, false)))
	equal(t, found, Plan{Standing: found.Standing})
	if found.Standing.Settings != nil {
		t.Fatalf("settings were read: %+v", found.Standing.Settings)
	}
}

func TestARoleHeldOutrightIsActiveAlreadyToo(t *testing.T) {
	found := planned(t, why, "entra", listed("active_entra", pimfake.EntraRole(pimfake.Fields{"assignmentType": "Assigned"})))
	if len(found.Changes) != 0 || found.Problem != "" {
		t.Fatalf("planned %+v", found.Plan)
	}
}

func TestARoleWhoseRequestWaitsIsNotAskedForAgain(t *testing.T) {
	found := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()),
		listed("requests_entra", pimfake.AskedFor(pimfake.EntraRole())))
	if len(found.Changes) != 0 || len(found.Body) != 0 {
		t.Fatalf("planned %+v, body %v", found.Plan, found.Body)
	}
	if found.Problem != Waiting || Waiting != "waiting for approval" {
		t.Fatalf("problem %q", found.Problem)
	}
}

func TestWhatTheServiceWillCheckIsSaidBeforeTheRequestGoes(t *testing.T) {
	found := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()), ruled("entra", pimfake.Rules()))
	equal(t, found.Notes, []string{
		"Global Reader needs approval by Security Leads: the request waits for it",
		"Global Reader needs MFA: if the request is refused, sign in again with MFA",
		"Global Reader asks for the authentication context c1, which cannot be given from " +
			"here: if the request is refused, activate it in the portal",
	})
}

func TestApprovalWithNobodyNamedSaysOnlyThatItIsNeeded(t *testing.T) {
	rules := pimfake.RulesOf("PT8H", []string{"Justification"}, true)
	rules[2].(pimfake.Fields)["setting"].(pimfake.Fields)["approvalStages"] = []any{}
	found := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()), ruled("entra", rules))
	equal(t, found.Notes, []string{"Global Reader needs approval: the request waits for it"})
}

// start is when a plan's request says the role is active from.
func start(t *testing.T, found Plan) any {
	t.Helper()
	schedule, _ := found.Body["scheduleInfo"].(map[string]any)
	return schedule["startDateTime"]
}

func TestTheStartIsSentInUTCWhereverTheClockIs(t *testing.T) {
	there := pimfake.Now.In(time.FixedZone("", 5*3600+30*60))
	found, err := planAt(t, why, "entra", there, pimfake.Me, listed("eligible_entra", pimfake.EntraRole()))
	if err != nil || start(t, found) != "2026-09-24T10:00:00Z" {
		t.Fatalf("starts %v, error %v", start(t, found), err)
	}
}

func TestThePrincipalIsSentAsAnObjectIDOrNotAtAll(t *testing.T) {
	mine := listed("eligible_entra", pimfake.EntraRole())
	found, err := planAt(t, why, "entra", pimfake.Now, strings.ToUpper(pimfake.Me), mine)
	if err != nil || found.Body["principalId"] != pimfake.Me {
		t.Fatalf("body %v, error %v", found.Body, err)
	}
	_, err = planAt(t, why, "entra", pimfake.Now, "ana@corp.example", mine)
	refused(t, err, errs.Input, "not an object id")
}

func TestARoleThatIsNobodysCannotBePlannedFor(t *testing.T) {
	one := standingOf(t, "entra", true, "member", listed("eligible_entra", pimfake.EntraRole()))
	one.Eligible = nil
	_, err := PlanChange(one, why, pimfake.Me, pimfake.Now)
	refused(t, err, errs.NotFound, "neither hold nor can activate Global Reader")
	if _, err = PlanChange(one, off, pimfake.Me, pimfake.Now); !errs.Is(err, errs.NotFound) {
		t.Fatalf("error %v, want not found", err)
	}
}

func TestAnActivationIsPlannedWithTheSettingsRead(t *testing.T) {
	one := standingOf(t, "entra", false, "member", listed("eligible_entra", pimfake.EntraRole()))
	_, err := PlanChange(one, why, pimfake.Me, pimfake.Now)
	// The caller's own mistake, not something to show a person: a plain error.
	if err == nil || errs.As(err) != nil || !strings.Contains(err.Error(), "settings read") {
		t.Fatalf("error %v", err)
	}
}

func TestWhatIsAskedIsCheckedBeforeAnythingIsPlanned(t *testing.T) {
	_, err := planFor(t, Asked{}, "entra", listed("eligible_entra", pimfake.EntraRole()))
	refused(t, err, errs.Input, "an activation says why")
}

// Deactivating.

func TestAnEntraRoleIsDeactivatedByItsDefinitionAndScope(t *testing.T) {
	found := planned(t, off, "entra", listed("eligible_entra", pimfake.EntraRole()),
		listed("active_entra", pimfake.Activated(pimfake.EntraRole())))
	equal(t, found.Changes, []changes.Change{{Field: "state", Before: "active", After: "eligible"}})
	equal(t, found.Body, map[string]any{
		"action": "selfDeactivate", "principalId": pimfake.Me, "roleDefinitionId": pimfake.Reader, "directoryScopeId": "/",
	})
	if len(found.Notes) != 0 {
		t.Fatalf("notes %v", found.Notes)
	}
}

func TestAGroupIsDeactivatedByItsIDAndAccess(t *testing.T) {
	found := planned(t, off, "groups", listed("eligible_groups", pimfake.GroupAccess()),
		listed("active_groups", pimfake.Activated(pimfake.GroupAccess())))
	equal(t, found.Body, map[string]any{
		"accessId": "member", "principalId": pimfake.Me, "groupId": pimfake.Group, "action": "selfDeactivate",
	})
}

func TestAnAzureRoleIsDeactivatedByTheEligibilityItCameFrom(t *testing.T) {
	found := planned(t, off, "azure", listed("eligible_azure", pimfake.AzureRole()),
		listed("active_azure", pimfake.Activated(pimfake.AzureRole())))
	equal(t, found.Body, map[string]any{"properties": map[string]any{
		"principalId": pimfake.Me, "roleDefinitionId": pimfake.Owner, "requestType": "SelfDeactivate",
		"linkedRoleEligibilityScheduleId": pimfake.Eligibility,
	}})
}

func TestAnAzureRoleNoLongerListedAsEligibleLinksByWhatTheActiveOneSays(t *testing.T) {
	other := "0a0a0a0a-0a0a-0a0a-0a0a-0a0a0a0a0a0a"
	active := pimfake.Activated(pimfake.AzureRole(pimfake.Fields{
		"roleEligibilityScheduleId":       "",
		"linkedRoleEligibilityScheduleId": pimfake.Scope + "/providers/Microsoft.Authorization/roleEligibilitySchedules/" + other,
	}))
	held := properties(t, planned(t, off, "azure", listed("active_azure", active)))
	if held["linkedRoleEligibilityScheduleId"] != other {
		t.Fatalf("properties %v", held)
	}
}

func TestARoleThatIsNotActiveIsAsAskedAlready(t *testing.T) {
	found := planned(t, off, "entra", listed("eligible_entra", pimfake.EntraRole()))
	equal(t, found, Plan{Standing: found.Standing})
}

func TestARoleAssignedOutrightCannotBeDeactivated(t *testing.T) {
	found := planned(t, off, "entra", listed("active_entra", pimfake.EntraRole(pimfake.Fields{"assignmentType": "Assigned"})))
	if len(found.Changes) != 0 || len(found.Body) != 0 {
		t.Fatalf("planned %+v, body %v", found.Plan, found.Body)
	}
	if found.Problem != AssignedOutright || AssignedOutright != "assigned outright, not activated" {
		t.Fatalf("problem %q", found.Problem)
	}
}

func TestARoleIsNotDeactivatedInItsFirstFiveMinutes(t *testing.T) {
	cases := []struct {
		name  string
		since any
		goes  bool
	}{
		{"a second short", "2026-09-24T09:55:01Z", false},
		{"five minutes to the second", "2026-09-24T09:55:00Z", true},
		{"an hour", "2026-09-24T09:00:00Z", true},
		{"not yet begun", "2026-09-24T10:30:00Z", false},
		{"not said", nil, true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			active := pimfake.ActivatedSince(pimfake.EntraRole(), test.since)
			found := planned(t, off, "entra", listed("eligible_entra", pimfake.EntraRole()), listed("active_entra", active))
			problem := ""
			if !test.goes {
				problem = "activated less than five minutes ago"
			}
			if (len(found.Changes) > 0) != test.goes || found.Problem != problem {
				t.Fatalf("planned %+v", found.Plan)
			}
		})
	}
}

// Carrying plans out.

// changer takes each request and answers with the next status, or error, it was given.
type changer struct {
	answers []any
	sent    []Plan
}

func answering(answers ...any) *changer { return &changer{answers: answers} }

func (c *changer) Change(_ context.Context, planned Plan) (string, error) {
	c.sent = append(c.sent, planned)
	if len(c.answers) == 0 {
		return "Provisioned", nil
	}
	answer := c.answers[0]
	c.answers = c.answers[1:]
	if err, failed := answer.(error); failed {
		return "", err
	}
	return answer.(string), nil
}

// three are a role to activate, one active already, and a group to activate.
func three(t *testing.T) []Plan {
	t.Helper()
	return []Plan{
		planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole())),
		planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()), listed("active_entra", pimfake.Activated(pimfake.EntraRole()))),
		planned(t, why, "groups", listed("eligible_groups", pimfake.GroupAccess())),
	}
}

// carried is CarryOut with the limit everything shares, failing the test on an error.
func carried(t *testing.T, client Changer, plans []Plan, write bool) ([]Outcome, *errs.Error) {
	t.Helper()
	outcomes, stopped, err := CarryOut(context.Background(), client, plans, write, changes.MaxChanges)
	if err != nil {
		t.Fatal(err)
	}
	return outcomes, stopped
}

func TestNothingIsSentWithoutWrite(t *testing.T) {
	client := answering()
	outcomes, stopped := carried(t, client, three(t), false)
	equal(t, results(outcomes), []string{"to change", "as asked already", "to change"})
	if stopped != nil || len(client.sent) != 0 {
		t.Fatalf("stopped %v, sent %d", stopped, len(client.sent))
	}
}

func TestEachPlanWithAChangeIsSentOnceInOrder(t *testing.T) {
	client := answering("Provisioned", "Granted")
	plans := three(t)
	outcomes, stopped := carried(t, client, plans, true)
	equal(t, results(outcomes), []string{"changed", "as asked already", "changed"})
	if stopped != nil {
		t.Fatalf("stopped %v", stopped)
	}
	equal(t, client.sent, []Plan{plans[0], plans[2]})
	for index, outcome := range outcomes {
		equal(t, outcome.Plan, plans[index])
	}
}

func TestARequestThatComesBackWaitingIsSaidToWait(t *testing.T) {
	for _, status := range []string{"PendingApproval", "pendingapproval", "PendingAdminDecision"} {
		t.Run(status, func(t *testing.T) {
			outcomes, stopped := carried(t, answering(status), three(t), true)
			equal(t, results(outcomes), []string{"waiting for approval", "as asked already", "changed"})
			if stopped != nil {
				t.Fatalf("stopped %v", stopped)
			}
		})
	}
}

func TestARequestTakenAndOnItsWayIsChanged(t *testing.T) {
	for _, status := range []string{"", "Accepted", "PendingProvisioning", "ScheduleCreated", "AdminApproved"} {
		t.Run(status, func(t *testing.T) {
			outcomes, _ := carried(t, answering(status), three(t)[:1], true)
			if outcomes[0].Result != "changed" {
				t.Fatalf("result %q", outcomes[0].Result)
			}
		})
	}
}

func TestARequestThatComesBackRefusedIsAFailureAndStopsTheRest(t *testing.T) {
	statuses := []string{"Denied", "AdminDenied", "Failed", "FailedAsResourceIsLocked", "Canceled", "Revoked", "TimedOut",
		"Invalid", "denied"}
	for _, status := range statuses {
		t.Run(status, func(t *testing.T) {
			client := answering(status)
			outcomes, stopped := carried(t, client, three(t), true)
			equal(t, results(outcomes), []string{"failed", "as asked already", "not attempted"})
			if stopped == nil || stopped.Kind != errs.API || stopped.Error() != "the request for Global Reader came back "+status {
				t.Fatalf("stopped %v", stopped)
			}
			if len(client.sent) != 1 {
				t.Fatalf("%d requests were sent", len(client.sent))
			}
		})
	}
}

func TestADeactivationThatComesBackRevokedIsDone(t *testing.T) {
	held := planned(t, off, "entra", listed("active_entra", pimfake.Activated(pimfake.EntraRole())))
	outcomes, stopped := carried(t, answering("Revoked"), []Plan{held}, true)
	equal(t, results(outcomes), []string{"changed"})
	if stopped != nil {
		t.Fatalf("stopped %v", stopped)
	}
}

func TestARequestTheServiceRefusesStopsTheRest(t *testing.T) {
	refusal := &errs.Error{Kind: errs.API, Message: "Graph PIM: HTTP 400", Status: 400}
	outcomes, stopped := carried(t, answering(refusal), three(t), true)
	equal(t, results(outcomes), []string{"failed", "as asked already", "not attempted"})
	if stopped != refusal {
		t.Fatalf("stopped %v, want the refusal itself", stopped)
	}
}

func TestARoleThatWaitsAlreadyOrCannotBeDeactivatedIsNotSent(t *testing.T) {
	waiting := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()),
		listed("requests_entra", pimfake.AskedFor(pimfake.EntraRole())))
	outright := planned(t, off, "entra", listed("active_entra", pimfake.EntraRole(pimfake.Fields{"assignmentType": "Assigned"})))
	client := answering()
	outcomes, _ := carried(t, client, []Plan{waiting, outright}, true)
	equal(t, results(outcomes), []string{"waiting for approval", "assigned outright, not activated"})
	if len(client.sent) != 0 {
		t.Fatalf("%d requests were sent", len(client.sent))
	}
}

func TestMoreRolesThanTheLimitChangesNone(t *testing.T) {
	client := answering()
	_, _, err := CarryOut(context.Background(), client, three(t), true, 1)
	refused(t, err, errs.Input, "2 roles would change, and the most in one run is 1")
	if len(client.sent) != 0 {
		t.Fatalf("%d requests were sent", len(client.sent))
	}
	outcomes, _, err := CarryOut(context.Background(), client, three(t), true, 2)
	if err != nil || len(client.sent) != 2 || len(outcomes) != 3 {
		t.Fatalf("sent %d, outcomes %d, error %v", len(client.sent), len(outcomes), err)
	}
}

func TestTheLimitIsTwentyUnlessSaid(t *testing.T) {
	if changes.MaxChanges != 20 {
		t.Fatalf("the limit is %d", changes.MaxChanges)
	}
	one := planned(t, why, "entra", listed("eligible_entra", pimfake.EntraRole()))
	plans := make([]Plan, 21)
	for index := range plans {
		plans[index] = one
	}
	client := answering()
	_, _, err := CarryOut(context.Background(), client, plans, true, changes.MaxChanges)
	refused(t, err, errs.Input, "21 roles would change")
	if len(client.sent) != 0 {
		t.Fatalf("%d requests were sent", len(client.sent))
	}
}

// What a refusal means.

func TestARefusalThatSaysWhyIsGivenWhatToDo(t *testing.T) {
	cases := []struct {
		name, message, code, says string
	}{
		{"mfa", `The following policy rules failed: ["MfaRule"]`, "RoleAssignmentRequestPolicy", "MFA"},
		{"context", "failed", "RoleAssignmentRequestAcrsValidationFailed", "authentication context"},
		{"too soon", "The active duration is too short", "ActiveDurationTooShort", "first five minutes"},
		{"active", "The Role assignment already exists.", "RoleAssignmentExists", "active already"},
		{"waiting", "pending", "PendingRoleAssignmentRequest", "waiting already"},
		{"reason", `rules failed: ["JustificationRule"]`, "", "a reason it will accept"},
		{"ticket", `rules failed: ["TicketingRule"]`, "", "--ticket"},
		{"duration", `rules failed: ["ExpirationRule"]`, "", "--for"},
		{"whatever the case", `rules failed: ["mfarule"]`, "", "MFA"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			refusal := &errs.Error{Kind: errs.API, Message: test.message, Status: 400, Code: test.code, RequestID: "r-1"}
			found := Explained(refusal)
			if !strings.Contains(found.Hint, test.says) {
				t.Fatalf("hint %q, want it to say %q", found.Hint, test.says)
			}
			if found.Kind != errs.API || found.Error() != test.message || found.Status != 400 || found.Code != test.code ||
				found.RequestID != "r-1" {
				t.Fatalf("explained as %+v", found)
			}
			// The service's own error is left as it was given.
			if refusal.Hint != "" {
				t.Fatalf("the refusal itself was given the hint %q", refusal.Hint)
			}
		})
	}
}

func TestARefusalThatDoesNotSayWhyIsLeftAsItWas(t *testing.T) {
	refusal := &errs.Error{Kind: errs.API, Message: "Graph PIM: HTTP 500", Status: 500, Hint: "try again"}
	if Explained(refusal) != refusal {
		t.Fatal("the refusal was not left as it was")
	}
}

func TestTheFirstReasonARefusalGivesIsTheOneExplained(t *testing.T) {
	refusal := &errs.Error{Kind: errs.API, Message: `rules failed: ["MfaRule", "TicketingRule"]`, Status: 400}
	if hint := Explained(refusal).Hint; !strings.Contains(hint, "MFA") {
		t.Fatalf("hint %q", hint)
	}
}

func TestTheTimeIsOnlyEverWhatItIsGiven(t *testing.T) {
	later := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	found, err := planAt(t, why, "entra", later, pimfake.Me, listed("eligible_entra", pimfake.EntraRole()))
	if err != nil || start(t, found) != "2030-01-02T03:04:05Z" {
		t.Fatalf("starts %v, error %v", start(t, found), err)
	}
}

func TestWhatIsSaidOfAGroupSaysWhichGroup(t *testing.T) {
	mine := listed("eligible_groups", pimfake.GroupAccess())
	plain := []string{"Justification"}
	_, err := planFor(t, why, "groups", mine, ruled("groups", pimfake.RulesOf("PT8H", []string{"Ticketing"}, false)))
	refused(t, err, errs.Input, "member of Platform Admins wants a ticket")
	_, err = planFor(t, lasts(why, 9*time.Hour), "groups", mine)
	refused(t, err, errs.Input, "member of Platform Admins can be active for 8h")
	_, err = planFor(t, why, "groups", mine, ruled("groups", pimfake.RulesOf("", plain, false)))
	refused(t, err, errs.Input, "settings of member of Platform Admins do not say")
	found := planned(t, why, "groups", mine, ruled("groups", pimfake.RulesOf("PT8H", plain, true)))
	equal(t, found.Notes, []string{"member of Platform Admins needs approval by Security Leads: the request waits for it"})
	_, stopped := carried(t, answering("Denied"), []Plan{found}, true)
	if stopped == nil || stopped.Error() != "the request for member of Platform Admins came back Denied" {
		t.Fatalf("stopped %v", stopped)
	}
	one := standingOf(t, "groups", true, "member", mine)
	one.Eligible = nil
	_, err = PlanChange(one, why, pimfake.Me, pimfake.Now)
	refused(t, err, errs.NotFound, "hold nor can activate member of Platform Admins")
}

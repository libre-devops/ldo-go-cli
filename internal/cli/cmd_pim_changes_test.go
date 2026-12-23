package cli

import (
	"context"
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/libre-devops/ldo-go-cli/internal/core/auth"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/pimfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/tokenfake"
	"github.com/libre-devops/ldo-go-cli/internal/microsoft"
)

// The pim commands that activate and deactivate a role, end to end over a fake tenant.

const pimStarts = "2026-09-24T10:00:00Z"

// signedInAs hands out tokens for whoever claims say, and for Resource Manager for
// whoever azure says when it is given.
type signedInAs struct{ claims, azure map[string]any }

func (s signedInAs) GetToken(_ context.Context, resource, tenantID string) (auth.AccessToken, error) {
	mine := s.claims
	if s.azure != nil && strings.Contains(resource, "management") {
		mine = s.azure
	}
	claims := userClaims(tenantID)
	// Whether a token is a user's is read from what it is given, as a real one's is.
	delete(claims, "idtyp")
	claims["aud"] = strings.TrimRight(resource, "/")
	maps.Copy(claims, mine)
	return auth.AccessToken{Token: tokenfake.JWT(claims), ExpiresOn: testNow.Add(time.Hour), TenantID: tenantID, Resource: resource}, nil
}

// pimRun is the commands' fakes: a tenant's PIM, and a harness whose requests go to it.
type pimRun struct {
	*harness
	tenant *pimfake.Tenant
}

// newPIMRun is a tenant where whoever is signed in is eligible for two Entra roles, a
// group and an Azure role, with none of them active, at the time the PIM fakes are for.
func newPIMRun(t *testing.T) *pimRun {
	t.Helper()
	tenant := pimfake.New(t)
	tenant.Eligible["entra"] = []pimfake.Fields{pimfake.EntraRole(), pimfake.EntraRoleAt(pimfake.SecurityAdmin, "/")}
	tenant.Eligible["groups"] = []pimfake.Fields{pimfake.GroupAccess()}
	tenant.Eligible["azure"] = []pimfake.Fields{pimfake.AzureRole()}
	run := &pimRun{harness: newHarness(t, tenant.Handler), tenant: tenant}
	run.rt.Now = func() time.Time { return pimfake.Now }
	run.signIn(map[string]any{"oid": pimfake.Me}, nil)
	return run
}

// signIn makes the run's tokens be for whoever claims say, and Resource Manager's for
// whoever azure says when it is given.
func (r *pimRun) signIn(claims, azure map[string]any) {
	r.rt.Credential = func(microsoft.Profile) (auth.TokenProvider, error) { return signedInAs{claims, azure}, nil }
}

// pim runs a pim command, and is its exit code.
func (r *pimRun) pim(args ...string) int {
	r.t.Helper()
	return r.run(append([]string{"pim"}, args...)...)
}

// exits fails the test unless a pim command exits code.
func (r *pimRun) exits(code int, args ...string) {
	r.t.Helper()
	if got := r.pim(args...); got != code {
		r.t.Fatalf("pim %v exited %d, want %d\nstdout:\n%s\nstderr:\n%s", args, got, code, r.out, r.err)
	}
}

// table is the rows of the last command's CSV: what it would change, or did.
func (r *pimRun) table() [][]string {
	lines := strings.Split(strings.TrimRight(r.out.String(), "\n"), "\n")
	rows := [][]string{}
	for _, line := range lines[1:] {
		rows = append(rows, strings.Split(line, ","))
	}
	return rows
}

// column is one cell of each of rows, counted from the end when it is negative.
func column(rows [][]string, index int) []string {
	found := []string{}
	for _, row := range rows {
		at := index
		if at < 0 {
			at += len(row)
		}
		found = append(found, row[at])
	}
	return found
}

// everyOther is the first row of each pair: an activation shows two for a role.
func everyOther(rows [][]string) [][]string {
	found := [][]string{}
	for index := 0; index < len(rows); index += 2 {
		found = append(found, rows[index])
	}
	return found
}

// said fails the test unless the last command's stderr holds every one of wanted.
func (r *pimRun) said(wanted ...string) {
	r.t.Helper()
	contains(r.t, r.err.String(), wanted...)
}

// endedWith fails the test unless the last command ended with an error of kind that says
// text.
func (r *pimRun) endedWith(kind errs.Kind, text string) {
	r.t.Helper()
	if !errs.Is(r.ended, kind) || !strings.Contains(r.ended.Error(), text) {
		r.t.Fatalf("ended with %v, want a %s error saying %q", r.ended, kind, text)
	}
}

// nothingSent fails the test if the tenant was sent anything that changes it.
func (r *pimRun) nothingSent() {
	r.t.Helper()
	if sent := r.tenant.Sent(); len(sent) != 0 {
		r.t.Fatalf("the tenant was sent %v", sent)
	}
}

// sentBodies are what each request that changed something held, in order.
func (r *pimRun) sentBodies() []map[string]any {
	found := []map[string]any{}
	for _, sent := range r.tenant.Sent() {
		found = append(found, sent.Body)
	}
	return found
}

// each is one field of each of bodies.
func each(bodies []map[string]any, field string) []any {
	found := []any{}
	for _, body := range bodies {
		found = append(found, body[field])
	}
	return found
}

var pimWhy = []string{"--reason", "On call"}

// pimToActivate is a tenant with a group whose membership can be activated, and is not
// active: what the recorded shape of activate is taken from.
func pimToActivate(t *testing.T) func() httpfake.Handler {
	tenant := pimfake.New(t)
	tenant.Eligible["groups"] = []pimfake.Fields{pimfake.GroupAccess()}
	return func() httpfake.Handler { return tenant.Handler }
}

// pimToDeactivate is a tenant with an Entra role activated an hour ago: what the recorded
// shape of deactivate is taken from.
func pimToDeactivate(t *testing.T) func() httpfake.Handler {
	tenant := pimfake.New(t)
	tenant.Eligible["entra"] = []pimfake.Fields{pimfake.EntraRole()}
	tenant.Active["entra"] = []pimfake.Fields{pimfake.Activated(pimfake.EntraRole())}
	return func() httpfake.Handler { return tenant.Handler }
}

// pimSignedInAsMe signs the harness in as the PIM fakes' user, at their time.
func pimSignedInAsMe(_ *testing.T, h *harness) []string {
	h.rt.Now = func() time.Time { return pimfake.Now }
	h.tokens.Claims["oid"] = pimfake.Me
	return nil
}

// line is a command line: its words, then more.
func line(words []string, more ...string) []string {
	return append(append([]string{}, words...), more...)
}

// Activating.

func TestWithoutWriteActivateOnlySaysWhatItWouldAskFor(t *testing.T) {
	run := newPIMRun(t)
	run.exits(3, "activate", "Global Reader", "--reason", "On call", "-o", "csv")
	if header := strings.Split(run.out.String(), "\n")[0]; header != "ROLE,SCOPE,CHANGE,FROM,TO,RESULT" {
		t.Fatalf("header %q", header)
	}
	alike(t, run.table(), [][]string{
		{"Global Reader", "/", "state", "eligible", "active", "to change"},
		{"Global Reader", "/", "duration", "-", "8h", "to change"},
	})
	run.nothingSent()
	run.said("1 role(s) to change, 0 as asked already (--write makes the changes)")
}

func TestWriteSendsTheRequestAndSaysTheRoleChanged(t *testing.T) {
	run := newPIMRun(t)
	run.exits(0, "activate", "Global Reader", "--reason", "On call", "--write", "-o", "csv")
	alike(t, column(run.table(), -1), []string{"changed", "changed"})
	alike(t, run.tenant.Sent(), []pimfake.Sent{{Method: "POST", Path: pimfake.RolesRequests, Body: map[string]any{
		"action": "selfActivate", "principalId": pimfake.Me, "roleDefinitionId": pimfake.Reader,
		"directoryScopeId": "/", "justification": "On call",
		"scheduleInfo": map[string]any{"startDateTime": pimStarts,
			"expiration": map[string]any{"type": "AfterDuration", "duration": "PT8H"}},
	}}})
	run.said("changed 1 role(s); 0 as asked already")
}

func TestARoleActiveByTheNextRunIsLeftAlone(t *testing.T) {
	run := newPIMRun(t)
	args := []string{"activate", "Global Reader", "--reason", "On call", "--write", "-o", "csv"}
	run.exits(0, args...)
	run.tenant.Active["entra"] = []pimfake.Fields{pimfake.Activated(pimfake.EntraRole())}
	run.exits(0, args...)
	alike(t, run.table(), [][]string{{"Global Reader", "/", "-", "-", "-", "as asked already"}})
	if sent := run.tenant.Sent(); len(sent) != 1 {
		t.Fatalf("sent %d times", len(sent))
	}
	run.said("changed 0 role(s); 1 as asked already")
}

func TestJSONGivesTheDurationAsTheAPIHasIt(t *testing.T) {
	run := newPIMRun(t)
	run.exits(3, "activate", "Global Reader", "--reason", "On call", "--for", "90m", "-o", "json")
	var shown any
	if err := json.Unmarshal(run.out.Bytes(), &shown); err != nil {
		t.Fatal(err)
	}
	alike(t, shown, any([]any{map[string]any{
		"role": "Global Reader", "scope": "/", "result": "to change",
		"changes": []any{
			map[string]any{"field": "state", "from": "eligible", "to": "active"},
			map[string]any{"field": "duration", "from": nil, "to": "PT1H30M"},
		},
	}}))
}

func TestSeveralRolesGoInOneRunAndOneNamedTwiceGoesOnce(t *testing.T) {
	run := newPIMRun(t)
	run.exits(0, "activate", "Global Reader", " Security Administrator ", pimfake.Reader, "--reason", "On call", "--write", "-o", "csv")
	alike(t, column(everyOther(run.table()), 0), []string{"Global Reader", "Security Administrator"})
	alike(t, each(run.sentBodies(), "roleDefinitionId"), []any{pimfake.Reader, pimfake.SecurityAdmin})
}

func TestARoleIsNamedWholeCommasAndAll(t *testing.T) {
	// Not as a list of names is elsewhere: a role's name has spaces in it, and may have a
	// comma, so each argument is one role.
	run := newPIMRun(t)
	run.exits(1, "activate", "Global Reader,Security Administrator", "--reason", "On call")
	run.endedWith(errs.NotFound, "no Entra role is named 'Global Reader,Security Administrator'")
	if help := run.ok("pim", "activate", "--help"); strings.Contains(help, "--from-file") {
		t.Fatalf("the help offers --from-file:\n%s", help)
	}
}

func TestForTicketAndTicketSystemGoWithTheRequest(t *testing.T) {
	run := newPIMRun(t)
	run.exits(0, "activate", "Global Reader", "-r", " Change 12 ", "--for", "2h", "--ticket", "CHG12",
		"--ticket-system", "ServiceNow", "--write")
	body := run.sentBodies()[0]
	if body["justification"] != "Change 12" {
		t.Fatalf("justification %q", body["justification"])
	}
	alike(t, body["scheduleInfo"].(map[string]any)["expiration"], any(map[string]any{"type": "AfterDuration", "duration": "PT2H"}))
	alike(t, body["ticketInfo"], any(map[string]any{"ticketNumber": "CHG12", "ticketSystem": "ServiceNow"}))
}

func TestAnAzureRoleIsPutUnderItsScope(t *testing.T) {
	run := newPIMRun(t)
	run.exits(0, "activate", "owner", "--scope", pimfake.Scope, "--reason", "On call", "--write", "-o", "csv")
	alike(t, run.table(), [][]string{
		{"Owner", "sub-platform-dev", "state", "eligible", "active", "changed"},
		{"Owner", "sub-platform-dev", "duration", "-", "8h", "changed"},
	})
	sent := run.tenant.Sent()
	if len(sent) != 1 || sent[0].Method != "PUT" ||
		!strings.HasPrefix(sent[0].Path, pimfake.Scope+"/providers/Microsoft.Authorization/roleAssignmentScheduleRequests/") {
		t.Fatalf("sent %v", sent)
	}
	alike(t, sent[0].Body["properties"], any(map[string]any{
		"principalId": pimfake.Me, "roleDefinitionId": pimfake.Owner, "requestType": "SelfActivate",
		"linkedRoleEligibilityScheduleId": pimfake.Eligibility, "justification": "On call",
		"scheduleInfo": map[string]any{"startDateTime": pimStarts,
			"expiration": map[string]any{"type": "AfterDuration", "duration": "PT8H"}},
	}))
}

func TestAGroupIsActivatedByNameOrIDAsMemberOrOwner(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Eligible["groups"] = append(run.tenant.Eligible["groups"], pimfake.GroupAccessOf(pimfake.Group, "owner"))
	run.exits(0, "activate", "--group", "Platform Admins", "--reason", "On call", "--write", "-o", "csv")
	alike(t, run.table()[0], []string{"member", "Platform Admins", "state", "eligible", "active", "changed"})
	run.exits(0, "activate", "--group", pimfake.Group, "--owner", "--reason", "On call", "--write")
	var asked [][3]any
	for _, sent := range run.tenant.Sent() {
		asked = append(asked, [3]any{sent.Path, sent.Body["accessId"], sent.Body["groupId"]})
	}
	alike(t, asked, [][3]any{
		{pimfake.GroupsRequests, "member", pimfake.Group},
		{pimfake.GroupsRequests, "owner", pimfake.Group},
	})
	expiration := run.sentBodies()[0]["scheduleInfo"].(map[string]any)["expiration"].(map[string]any)
	if expiration["type"] != "afterDuration" {
		t.Fatalf("the expiration is %v", expiration)
	}
}

func TestSeveralGroupsGoInOneRun(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Eligible["groups"] = append(run.tenant.Eligible["groups"], pimfake.GroupAccessOf(pimfake.OtherGroup, "member"))
	run.exits(0, "activate", "--group", pimfake.Group, "--group", pimfake.OtherGroup, "--reason", "On call", "--write")
	alike(t, each(run.sentBodies(), "groupId"), []any{pimfake.Group, pimfake.OtherGroup})
}

func TestADirectoryScopeSaysWhichOfARolesScopes(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Eligible["entra"] = append(run.tenant.Eligible["entra"], pimfake.EntraRoleAt(pimfake.Reader, pimfake.Unit))
	run.exits(1, "activate", "Global Reader", "--reason", "On call", "--write")
	if !errs.Is(run.ended, errs.Ambiguous) || errs.HintOf(run.ended) != "say which with --directory-scope: /, "+pimfake.Unit {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
	run.exits(0, "activate", "Global Reader", "--directory-scope", pimfake.Unit, "--reason", "On call", "--write")
	alike(t, each(run.sentBodies(), "directoryScopeId"), []any{pimfake.Unit})
}

func TestARoleThatNeedsApprovalIsAskedForAndThenWaits(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Rules["entra"] = pimfake.RulesOf("PT8H", []string{"Justification"}, true)
	run.tenant.Answers = []any{"PendingApproval"}
	args := []string{"activate", "Global Reader", "--reason", "On call", "--write", "-o", "csv"}
	run.exits(3, args...)
	alike(t, column(run.table(), -1), []string{"waiting for approval", "waiting for approval"})
	run.said("Global Reader needs approval by Security Leads: the request waits for it",
		"changed 0 role(s); 0 as asked already", "1 role(s) waiting for approval")
	if sent := run.tenant.Sent(); len(sent) != 1 {
		t.Fatalf("sent %d times", len(sent))
	}
	// The request is listed now, so a second run sends nothing and says it waits.
	run.tenant.Requests["entra"] = []pimfake.Fields{pimfake.AskedFor(pimfake.EntraRole())}
	run.exits(3, args...)
	alike(t, run.table(), [][]string{{"Global Reader", "/", "-", "-", "-", "waiting for approval"}})
	run.said("role Global Reader was waiting for approval: left alone")
	if strings.Contains(run.err.String(), "role(s) waiting for approval") {
		t.Fatalf("the role is counted as newly waiting:\n%s", run.err)
	}
	if sent := run.tenant.Sent(); len(sent) != 1 {
		t.Fatalf("sent %d times", len(sent))
	}
}

func TestWhatMicrosoftWillCheckIsSaidBeforeTheRequestGoes(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Rules["entra"] = pimfake.Rules()
	run.exits(3, "activate", "Global Reader", "--reason", "On call")
	run.said("Global Reader needs MFA", "authentication context c1")
	run.nothingSent()
}

func TestWhatCannotBeAskedStopsTheRunWithNothingSent(t *testing.T) {
	cases := []struct {
		name    string
		more    []string
		message string
	}{
		{"too long", []string{"--for", "9h"}, "can be active for 8h at most"},
		{"no unit", []string{"--for", "8"}, "'8' has no unit"},
		{"seconds", []string{"--for", "90s"}, "whole minutes"},
		{"a blank reason", []string{"--reason", " "}, "an activation says why"},
		{"a system alone", []string{"--ticket-system", "ServiceNow"}, "only with the ticket's number"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			run := newPIMRun(t)
			run.exits(1, line(line([]string{"activate", "Global Reader", "--reason", "On call"}, test.more...), "--write")...)
			run.endedWith(errs.Input, test.message)
			run.nothingSent()
		})
	}
}

func TestARoleThatWantsATicketStopsEveryRoleInTheRun(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Rules["entra"] = pimfake.RulesOf("PT8H", []string{"Ticketing"}, false)
	run.exits(1, "activate", "Global Reader", "Security Administrator", "--reason", "On call", "--write")
	if !errs.Is(run.ended, errs.Input) || run.ended.Error() != "Global Reader wants a ticket" {
		t.Fatalf("ended with %v", run.ended)
	}
	run.nothingSent()
}

func TestARoleThatIsNotMineStopsTheRunBeforeAnythingIsSent(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Eligible["entra"] = []pimfake.Fields{pimfake.EntraRole()}
	run.exits(1, "activate", "Global Reader", "Security Administrator", "--reason", "On call", "--write")
	run.endedWith(errs.NotFound, "the Entra role Security Administrator")
	run.nothingSent()
	run.exits(1, "activate", "Owner", "--scope", pimfake.OtherScope, "--reason", "On call", "--write")
	if !errs.Is(run.ended, errs.NotFound) || errs.HintOf(run.ended) != "it is yours at: "+pimfake.Scope {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
	run.nothingSent()
}

func TestMoreRolesThanMaxChangesSendsNone(t *testing.T) {
	run := newPIMRun(t)
	args := []string{"activate", "Global Reader", "Security Administrator", "--reason", "On call", "--max-changes", "1"}
	run.exits(3, args...)
	run.said("more than one run changes (1)")
	run.exits(1, line(args, "--write")...)
	run.endedWith(errs.Input, "2 roles would change, and the most in one run is 1")
	run.nothingSent()
}

func TestARequestRefusedShowsHowFarTheRunGotAndWhy(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Answers = []any{"Provisioned", httpfake.GraphError(400, "RoleAssignmentRequestPolicyValidationFailed",
		`The following policy rules failed: ["MfaRule"]`)}
	run.exits(1, "activate", "Global Reader", "Security Administrator", pimfake.Reader, "--reason", "On call", "--write", "-o", "csv")
	if !errs.Is(run.ended, errs.API) || !strings.Contains(errs.HintOf(run.ended), "sign in again with MFA") {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
	rows := everyOther(run.table())
	alike(t, column(rows, 0), []string{"Global Reader", "Security Administrator"})
	alike(t, column(rows, -1), []string{"changed", "failed"})
	if sent := run.tenant.Sent(); len(sent) != 2 {
		t.Fatalf("sent %d times", len(sent))
	}
}

func TestARequestThatComesBackDeniedIsAFailure(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Answers = []any{"Denied"}
	run.exits(1, "activate", "Global Reader", "--reason", "On call", "--write", "-o", "csv")
	alike(t, column(run.table(), -1), []string{"failed", "failed"})
	if run.ended.Error() != "the request for Global Reader came back Denied" {
		t.Fatalf("ended with %v", run.ended)
	}
}

// Who is signed in.

func TestTheRequestNamesWhoeverTheTokenIsForAndNobodyElse(t *testing.T) {
	run := newPIMRun(t)
	other := "12121212-1212-1212-1212-121212121212"
	run.signIn(map[string]any{"oid": other}, nil)
	run.exits(0, "activate", "Global Reader", "--reason", "On call", "--write")
	if got := run.sentBodies()[0]["principalId"]; got != other {
		t.Fatalf("the request names %v", got)
	}
	for _, command := range []string{"activate", "deactivate"} {
		if help := run.ok("pim", command, "--help"); strings.Contains(help, "--user") {
			t.Fatalf("%s offers --user:\n%s", command, help)
		}
	}
}

func TestASignInThatIsNobodysToActivateWithReadsNothing(t *testing.T) {
	cases := []struct {
		name    string
		claims  map[string]any
		message string
	}{
		{"an app", map[string]any{"oid": pimfake.Me, "idtyp": "app"}, "signs in as an app"},
		{"nobody", map[string]any{}, "does not say who it is for"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			run := newPIMRun(t)
			run.signIn(test.claims, nil)
			run.exits(1, "activate", "Global Reader", "--reason", "On call", "--write")
			run.endedWith(errs.Config, test.message)
			if read := run.tenant.Read(); len(read) != 0 {
				t.Fatalf("read %v", read)
			}
			run.nothingSent()
		})
	}
}

func TestATokenWithoutTheScopesSaysWhichSignInHasThem(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Fail["roleEligibilityScheduleInstances"] = httpfake.GraphError(403, "UnknownError",
		`{"errorCode":"PermissionScopeNotGranted","message":"missing scope"}`)
	run.exits(1, "activate", "Global Reader", "--reason", "On call")
	if !errs.Is(run.ended, errs.API) || !strings.Contains(errs.HintOf(run.ended), `auth = "interactive"`) {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
	run.exits(1, "activate", "Owner", "--scope", pimfake.Scope, "--reason", "On call")
	if !errs.Is(run.ended, errs.API) || strings.Contains(errs.HintOf(run.ended), `auth = "interactive"`) {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
}

func TestARequestRefusedForWantOfAScopeSaysWhichSignInHasIt(t *testing.T) {
	// Not one of the Python's cases: it reads the same line there, and asserts nothing of it.
	run := newPIMRun(t)
	run.tenant.Answers = []any{httpfake.GraphError(403, "UnknownError",
		`{"errorCode":"PermissionScopeNotGranted","message":"missing scope"}`)}
	run.exits(1, "activate", "Global Reader", "--reason", "On call", "--write", "-o", "csv")
	if !errs.Is(run.ended, errs.API) || !strings.Contains(errs.HintOf(run.ended), `auth = "interactive"`) {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
	alike(t, column(run.table(), -1), []string{"failed", "failed"})
}

func TestARefusedRoleSaysWhyAndNotWhatA403MostOftenMeans(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Answers = []any{httpfake.GraphError(403, "RoleAssignmentRequestPolicyValidationFailed",
		`The following policy rules failed: ["MfaRule"]`)}
	run.exits(1, "activate", "Global Reader", "--reason", "On call", "--write", "-o", "csv")
	if !strings.Contains(errs.HintOf(run.ended), "sign in again with MFA") {
		t.Fatalf("ended with %v, hint %q", run.ended, errs.HintOf(run.ended))
	}
}

// How the roles are named.

func TestRolesNamedInAWayThatDoesNotSayWhichAreRefused(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		message string
	}{
		{"nothing", nil, "name a role, or a group with --group"},
		{"owner of a role", []string{"--owner", "Global Reader"}, "--owner goes with --group"},
		{"a blank role", []string{"Global Reader", " "}, "a role or a group is named by something"},
		{"a blank group", []string{"--group", ""}, "a role or a group is named by something"},
		{"both", []string{"Global Reader", "--group", "Platform Admins"}, "give roles, or groups with --group"},
		{"a group's scope", []string{"--group", "Platform Admins", "--scope", pimfake.Scope}, "give roles, or groups with --group"},
		{"a group's unit", []string{"--group", "Platform Admins", "--directory-scope", "/"}, "give roles, or groups with --group"},
		{"two scopes", []string{"Owner", "--scope", pimfake.Scope, "--directory-scope", "/"},
			"an Azure role (--scope) or an Entra role (--directory-scope), not both"},
	}
	for _, command := range []string{"activate", "deactivate"} {
		for _, test := range cases {
			t.Run(command+" "+test.name, func(t *testing.T) {
				run := newPIMRun(t)
				args := line([]string{command}, test.args...)
				if command == "activate" {
					args = line(args, pimWhy...)
				}
				run.exits(2, line(args, "--write")...)
				contains(t, usageError(run.err.String()), test.message)
				if read := run.tenant.Read(); len(read) != 0 {
					t.Fatalf("read %v", read)
				}
				run.nothingSent()
			})
		}
	}
}

func TestActivateNeedsAReason(t *testing.T) {
	run := newPIMRun(t)
	run.exits(2, "activate", "Global Reader", "--write")
	contains(t, usageError(run.err.String()), "--reason")
	if read := run.tenant.Read(); len(read) != 0 {
		t.Fatalf("read %v", read)
	}
	run.nothingSent()
}

// Deactivating.

func TestDeactivateOnlySaysWhatItWouldDoUntilGivenWrite(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Active["entra"] = []pimfake.Fields{pimfake.Activated(pimfake.EntraRole())}
	run.exits(3, "deactivate", "Global Reader", "-o", "csv")
	alike(t, run.table(), [][]string{{"Global Reader", "/", "state", "active", "eligible", "to change"}})
	run.nothingSent()
	run.exits(0, "deactivate", "Global Reader", "--write", "-o", "csv")
	alike(t, run.table(), [][]string{{"Global Reader", "/", "state", "active", "eligible", "changed"}})
	alike(t, run.tenant.Sent(), []pimfake.Sent{{Method: "POST", Path: pimfake.RolesRequests, Body: map[string]any{
		"action": "selfDeactivate", "principalId": pimfake.Me, "roleDefinitionId": pimfake.Reader, "directoryScopeId": "/",
	}}})
	run.tenant.Active["entra"] = nil
	run.exits(0, "deactivate", "Global Reader", "--write", "-o", "csv")
	alike(t, run.table(), [][]string{{"Global Reader", "/", "-", "-", "-", "as asked already"}})
	if sent := run.tenant.Sent(); len(sent) != 1 {
		t.Fatalf("sent %d times", len(sent))
	}
}

func TestDeactivateReadsNeitherRequestsNorSettings(t *testing.T) {
	cases := []struct {
		area  string
		item  pimfake.Fields
		named []string
	}{
		{"entra", pimfake.EntraRole(), []string{"Global Reader"}},
		{"groups", pimfake.GroupAccess(), []string{"--group", "Platform Admins"}},
		{"azure", pimfake.AzureRole(), []string{"Owner", "--scope", pimfake.Scope}},
	}
	for _, test := range cases {
		t.Run(test.area, func(t *testing.T) {
			run := newPIMRun(t)
			run.tenant.Active[test.area] = []pimfake.Fields{pimfake.Activated(test.item)}
			run.exits(3, line([]string{"deactivate"}, test.named...)...)
			read := run.tenant.Read()
			if len(read) == 0 {
				t.Fatal("nothing was read")
			}
			for _, path := range read {
				if strings.Contains(path, "Requests") || strings.Contains(strings.ToLower(path), "olicy") {
					t.Fatalf("read %s", path)
				}
			}
		})
	}
}

func TestAnAzureRoleAndAGroupAreDeactivatedWhereTheyAre(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Active["azure"] = []pimfake.Fields{pimfake.Activated(pimfake.AzureRole())}
	run.tenant.Active["groups"] = []pimfake.Fields{pimfake.Activated(pimfake.GroupAccess())}
	run.exits(0, "deactivate", "Owner", "--scope", pimfake.Scope, "--write")
	run.exits(0, "deactivate", "--group", "Platform Admins", "--write")
	sent := run.tenant.Sent()
	if len(sent) != 2 || sent[0].Method != "PUT" || sent[1].Method != "POST" || sent[1].Path != pimfake.GroupsRequests ||
		!strings.HasPrefix(sent[0].Path, pimfake.Scope+"/providers/Microsoft.Authorization/") {
		t.Fatalf("sent %v", sent)
	}
	alike(t, sent[0].Body, map[string]any{"properties": map[string]any{
		"principalId": pimfake.Me, "roleDefinitionId": pimfake.Owner, "requestType": "SelfDeactivate",
		"linkedRoleEligibilityScheduleId": pimfake.Eligibility,
	}})
	alike(t, sent[1].Body, map[string]any{
		"accessId": "member", "principalId": pimfake.Me, "groupId": pimfake.Group, "action": "selfDeactivate",
	})
}

func TestARoleAssignedOutrightIsLeftAloneWithAWarning(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Active["entra"] = []pimfake.Fields{pimfake.EntraRole(pimfake.Fields{"assignmentType": "Assigned"})}
	run.exits(3, "deactivate", "Global Reader", "--write", "-o", "csv")
	alike(t, run.table(), [][]string{{"Global Reader", "/", "-", "-", "-", `"assigned outright`, ` not activated"`}})
	run.said("role Global Reader was assigned outright, not activated: left alone")
	run.nothingSent()
}

func TestARoleInItsFirstFiveMinutesIsLeftAloneWithAWarning(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Active["entra"] = []pimfake.Fields{pimfake.ActivatedSince(pimfake.EntraRole(), "2026-09-24T09:56:00Z")}
	run.exits(3, "deactivate", "Global Reader", "--write", "-o", "csv")
	if result := column(run.table(), -1)[0]; result != "activated less than five minutes ago" {
		t.Fatalf("result %q", result)
	}
	run.said("was activated less than five minutes ago: left alone")
	run.nothingSent()
}

func TestDeactivateTakesNoReasonDurationOrTicket(t *testing.T) {
	for _, option := range []string{"--reason", "--for", "--ticket", "--ticket-system"} {
		t.Run(option, func(t *testing.T) {
			run := newPIMRun(t)
			run.exits(2, "deactivate", "Global Reader", option, "x")
			contains(t, usageError(run.err.String()), "unknown flag: "+option)
			run.nothingSent()
		})
	}
}

func TestTheHelpSaysNothingIsSentWithoutWrite(t *testing.T) {
	for _, command := range []string{"activate", "deactivate"} {
		t.Run(command, func(t *testing.T) {
			run := newPIMRun(t)
			contains(t, usageError(run.ok("pim", command, "--help")), "Without --write this only says", "--max-changes")
		})
	}
}

func TestAGroupThatIsLeftAloneIsNamedInTheWarning(t *testing.T) {
	run := newPIMRun(t)
	run.tenant.Requests["groups"] = []pimfake.Fields{pimfake.AskedFor(pimfake.GroupAccess())}
	run.exits(3, "activate", "--group", pimfake.Group, "--reason", "On call", "--write", "-o", "csv")
	alike(t, run.table(), [][]string{{"member", "Platform Admins", "-", "-", "-", "waiting for approval"}})
	run.said("role member of Platform Admins was waiting for approval: left alone")
	run.nothingSent()
}

func TestWhoIsSignedInIsReadFromTheTokenTheAreasAPIIsSent(t *testing.T) {
	run := newPIMRun(t)
	other := "abcdef12-3456-7890-abcd-ef1234567890"
	run.signIn(map[string]any{"oid": pimfake.Me}, map[string]any{"oid": other})
	run.exits(0, "activate", "Owner", "--scope", pimfake.Scope, "--reason", "On call", "--write")
	run.exits(0, "activate", "Global Reader", "--reason", "On call", "--write")
	bodies := run.sentBodies()
	if len(bodies) != 2 {
		t.Fatalf("sent %d times", len(bodies))
	}
	if got := bodies[0]["properties"].(map[string]any)["principalId"]; got != other {
		t.Fatalf("the Azure request names %v", got)
	}
	if got := bodies[1]["principalId"]; got != pimfake.Me {
		t.Fatalf("the Graph request names %v", got)
	}
}

// What the commands are kept out of, and what they run on.

func TestTheSelfTestNeverActivatesOrDeactivatesARole(t *testing.T) {
	// One flag from giving the person running the battery a role, in a tenant that may
	// email its approvers.
	for _, item := range selfTestCases() {
		line := strings.Join(item.args, " ")
		for _, write := range []string{"pim activate", "pim deactivate"} {
			if strings.HasPrefix(line, write) {
				t.Fatalf("the self-test runs %q", line)
			}
		}
	}
}

func TestTheTimeOfDayIsTheClocksUnlessATestSetsIt(t *testing.T) {
	if (&Runtime{}).Now != nil {
		t.Fatal("a runtime starts with a time of its own")
	}
	set := &Runtime{Now: func() time.Time { return pimfake.Now }}
	if got := set.Clock(); !got.Equal(pimfake.Now) {
		t.Fatalf("the time is %v", got)
	}
}

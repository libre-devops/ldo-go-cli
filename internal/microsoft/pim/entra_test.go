package pim

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/pimfake"
)

// Activating and deactivating an Entra role or a group, through Graph.

// reads are the paths a tenant was read at that hold part.
func reads(tenant *pimfake.Tenant, part string) []string {
	var found []string
	for _, path := range tenant.Read() {
		if strings.Contains(path, part) {
			found = append(found, path)
		}
	}
	return found
}

// timedOut is a request that got no answer in time.
type timedOut struct{}

func (timedOut) Error() string   { return "slow" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

// reset is a connection that was cut before an answer came.
func reset() error {
	return &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
}

func TestRolesAreReadOnceForAllOfThemAndARoleNamedTwiceIsGivenOnce(t *testing.T) {
	client, _, tenant := pimClients(t, listed("eligible_entra", pimfake.EntraRole(), pimfake.EntraRoleAt(pimfake.SecurityAdmin, "/")))
	found, err := client.RoleStandings(context.Background(),
		[]string{"Global Reader", "security administrator", strings.ToUpper(pimfake.Reader), " Global Reader "}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	var named [][2]string
	for _, one := range found {
		named = append(named, [2]string{one.Role, one.Place})
		if one.Settings == nil {
			t.Fatalf("%s has no settings read", one.Role)
		}
	}
	equal(t, named, [][2]string{{"Global Reader", "/"}, {"Security Administrator", "/"}})
	// Each role's settings are read once, however often it is named.
	if policies := reads(tenant, "roleManagementPolicyAssignments"); len(policies) != 2 {
		t.Fatalf("settings were read %d times", len(policies))
	}
	var lists []string
	for _, path := range reads(tenant, "filterByCurrentUser") {
		parts := strings.Split(path, "/")
		lists = append(lists, parts[len(parts)-2])
	}
	slices.Sort(lists)
	equal(t, lists, []string{"roleAssignmentScheduleInstances", "roleAssignmentScheduleRequests", "roleEligibilityScheduleInstances"})
	if len(tenant.Sent()) != 0 {
		t.Fatalf("sent %v", tenant.Sent())
	}
}

func TestARoleThatWouldNotBeActivatedHasNoSettingsRead(t *testing.T) {
	client, _, tenant := pimClients(t, listed("eligible_entra", pimfake.EntraRole()),
		listed("active_entra", pimfake.Activated(pimfake.EntraRole())))
	found, err := client.RoleStandings(context.Background(), []string{"Global Reader"}, nil, true)
	if err != nil || found[0].Settings != nil {
		t.Fatalf("stands %+v, error %v", found, err)
	}
	if policies := reads(tenant, "roleManagementPolicyAssignments"); len(policies) != 0 {
		t.Fatalf("settings were read: %v", policies)
	}
}

func TestDeactivatingReadsNeitherRequestsNorSettings(t *testing.T) {
	client, _, tenant := pimClients(t, listed("eligible_entra", pimfake.EntraRole()),
		listed("requests_entra", pimfake.AskedFor(pimfake.EntraRole())))
	found, err := client.RoleStandings(context.Background(), []string{"Global Reader"}, nil, false)
	if err != nil || found[0].Waiting != nil || found[0].Settings != nil {
		t.Fatalf("stands %+v, error %v", found, err)
	}
	if len(reads(tenant, "Requests")) != 0 || len(reads(tenant, "policies")) != 0 {
		t.Fatalf("read %v", tenant.Read())
	}
}

func TestADirectoryScopeSaysWhereARoleIsMeant(t *testing.T) {
	client, _, _ := pimClients(t, listed("eligible_entra", pimfake.EntraRole(), pimfake.EntraRoleAt(pimfake.Reader, pimfake.Unit)))
	found, err := client.RoleStandings(context.Background(), []string{"Global Reader"}, text(pimfake.Unit), true)
	if err != nil || len(found) != 1 || found[0].Place != pimfake.Unit {
		t.Fatalf("stands %+v, error %v", found, err)
	}
}

func TestARoleNobodyHasNamedSoIsNotFound(t *testing.T) {
	client, _, _ := pimClients(t, listed("eligible_entra", pimfake.EntraRole()))
	_, err := client.RoleStandings(context.Background(), []string{"Global Reeder"}, nil, true)
	refused(t, err, errs.NotFound, "no Entra role is named 'Global Reeder'")
}

func TestGroupsAreReadOnceAndAGroupNamedTwiceIsGivenOnce(t *testing.T) {
	client, _, tenant := pimClients(t, listed("eligible_groups", pimfake.GroupAccess(), pimfake.GroupAccessOf(pimfake.Group, "owner")))
	ctx := context.Background()
	found, err := client.GroupStandings(ctx, []string{"Platform Admins", pimfake.Group, " platform admins "}, "member", true)
	if err != nil || len(found) != 1 {
		t.Fatalf("stands %+v, error %v", found, err)
	}
	if got := [3]string{found[0].Role, found[0].Scope, found[0].Place}; got != [3]string{"member", "Platform Admins", pimfake.Group} {
		t.Fatalf("stands %v", got)
	}
	if found[0].Settings == nil {
		t.Fatal("no settings were read")
	}
	if policies := reads(tenant, "roleManagementPolicyAssignments"); len(policies) != 1 {
		t.Fatalf("settings were read %d times", len(policies))
	}
	owners, err := client.GroupStandings(ctx, []string{pimfake.Group}, "owner", false)
	if err != nil || len(owners) != 1 || owners[0].Role != "owner" || owners[0].Settings != nil {
		t.Fatalf("stands %+v, error %v", owners, err)
	}
	if len(tenant.Sent()) != 0 {
		t.Fatalf("sent %v", tenant.Sent())
	}
}

func TestAGroupIsAMembersOrAnOwnersAndNothingElse(t *testing.T) {
	client, _, tenant := pimClients(t)
	_, err := client.GroupStandings(context.Background(), []string{pimfake.Group}, "guest", true)
	// The caller's own mistake: a plain error, and nothing read for it.
	if err == nil || errs.As(err) != nil || !strings.Contains(err.Error(), "member or owner") {
		t.Fatalf("error %v", err)
	}
	if len(tenant.Read()) != 0 {
		t.Fatalf("read %v", tenant.Read())
	}
}

// sentFor plans the one role for asked, ready to send, and gives the tenant it goes to.
func sentFor(t *testing.T, asked Asked, area string, listings ...listing) (*GraphClient, *pimfake.Tenant, Plan) {
	t.Helper()
	client, _, tenant := pimClients(t, listings...)
	ctx := context.Background()
	var found []Standing
	var err error
	if area == "groups" {
		found, err = client.GroupStandings(ctx, []string{pimfake.Group}, "member", !asked.Deactivate)
	} else {
		found, err = client.RoleStandings(ctx, []string{"Global Reader"}, nil, !asked.Deactivate)
	}
	if err != nil {
		t.Fatal(err)
	}
	planned, err := PlanChange(found[0], asked, pimfake.Me, pimfake.Now)
	if err != nil {
		t.Fatal(err)
	}
	return client, tenant, planned
}

var onCall = Asked{Reason: "On call"}

func TestAnEntraRequestIsPostedOnceAndItsStatusGiven(t *testing.T) {
	client, tenant, planned := sentFor(t, onCall, "entra", listed("eligible_entra", pimfake.EntraRole()))
	tenant.Answers = []any{"Granted"}
	status, err := client.Change(context.Background(), planned)
	if err != nil || status != "Granted" {
		t.Fatalf("status %q, error %v", status, err)
	}
	equal(t, tenant.Sent(), []pimfake.Sent{{Method: "POST", Path: pimfake.RolesRequests, Body: planned.Body}})
}

func TestAGroupRequestGoesToTheGroupsOwnCollection(t *testing.T) {
	client, tenant, planned := sentFor(t, off, "groups", listed("eligible_groups", pimfake.GroupAccess()),
		listed("active_groups", pimfake.Activated(pimfake.GroupAccess())))
	status, err := client.Change(context.Background(), planned)
	if err != nil || status != "Provisioned" {
		t.Fatalf("status %q, error %v", status, err)
	}
	equal(t, tenant.Sent(), []pimfake.Sent{{Method: "POST", Path: pimfake.GroupsRequests, Body: planned.Body}})
}

func TestARequestAnsweredWithNothingHasNoStatus(t *testing.T) {
	client, tenant, planned := sentFor(t, onCall, "entra", listed("eligible_entra", pimfake.EntraRole()))
	tenant.Answers = []any{httpfake.Reply{Status: 201}}
	status, err := client.Change(context.Background(), planned)
	if err != nil || status != "" {
		t.Fatalf("status %q, error %v", status, err)
	}
}

func TestARequestThatMayHaveBeenTakenIsNotSentAgain(t *testing.T) {
	failures := map[string]httpfake.Reply{
		"503":              httpfake.Status(503, map[string]any{}),
		"connection reset": {Err: reset()},
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			client, tenant, planned := sentFor(t, onCall, "entra", listed("eligible_entra", pimfake.EntraRole()))
			tenant.Answers = []any{failure, "Provisioned"}
			if _, err := client.Change(context.Background(), planned); !errs.Is(err, errs.API) {
				t.Fatalf("error %v, want an API error", err)
			}
			if len(tenant.Sent()) != 1 {
				t.Fatalf("sent %d times", len(tenant.Sent()))
			}
		})
	}
}

func TestARequestTheServiceDidNotTakeIsSentAgain(t *testing.T) {
	client, tenant, planned := sentFor(t, onCall, "entra", listed("eligible_entra", pimfake.EntraRole()))
	throttled := httpfake.Reply{Status: 429, Body: map[string]any{}, Headers: map[string]string{"Retry-After": "0"}}
	tenant.Answers = []any{throttled, "Provisioned"}
	status, err := client.Change(context.Background(), planned)
	if err != nil || status != "Provisioned" {
		t.Fatalf("status %q, error %v", status, err)
	}
	if len(tenant.Sent()) != 2 {
		t.Fatalf("sent %d times", len(tenant.Sent()))
	}
}

func TestARefusalSaysWhatToDoWhenTheServiceSaysWhy(t *testing.T) {
	client, tenant, planned := sentFor(t, onCall, "entra", listed("eligible_entra", pimfake.EntraRole()))
	tenant.Answers = []any{httpfake.GraphError(400, "RoleAssignmentRequestPolicyValidationFailed",
		`The following policy rules failed: ["MfaRule"]`)}
	_, err := client.Change(context.Background(), planned)
	refused(t, err, errs.API, "MfaRule")
	found := errs.As(err)
	if !strings.Contains(found.Hint, "sign in again with MFA") || found.Status != http.StatusBadRequest {
		t.Fatalf("hint %q, status %d", found.Hint, found.Status)
	}
}

func TestAnAzurePlanIsNotSentThroughGraph(t *testing.T) {
	client, tenant, planned := sentFor(t, onCall, "entra", listed("eligible_entra", pimfake.EntraRole()))
	planned.Standing.Area = "azure"
	_, err := client.Change(context.Background(), planned)
	if err == nil || errs.As(err) != nil || !strings.Contains(err.Error(), "Resource Manager") {
		t.Fatalf("error %v", err)
	}
	if len(tenant.Sent()) != 0 {
		t.Fatalf("sent %v", tenant.Sent())
	}
}

func TestAnOwnersSettingsAreTheOwnersNotTheMembers(t *testing.T) {
	client, _, _ := pimClients(t, listed("eligible_groups", pimfake.GroupAccess(), pimfake.GroupAccessOf(pimfake.Group, "owner")),
		ruled("owners", pimfake.RulesOf("PT2H", []string{"Justification"}, false)))
	ctx := context.Background()
	owner, err := client.GroupStandings(ctx, []string{pimfake.Group}, "owner", true)
	if err != nil {
		t.Fatal(err)
	}
	member, err := client.GroupStandings(ctx, []string{pimfake.Group}, "member", true)
	if err != nil {
		t.Fatal(err)
	}
	if owner[0].Settings == nil || member[0].Settings == nil {
		t.Fatalf("owner %+v, member %+v", owner[0].Settings, member[0].Settings)
	}
	if owner[0].Settings.MaxActivation != "PT2H" || member[0].Settings.MaxActivation != "PT8H" {
		t.Fatalf("owner %q, member %q", owner[0].Settings.MaxActivation, member[0].Settings.MaxActivation)
	}
}

// Reading Entra roles and groups: the Python's cases, one for one.

const globalAdmin = "62e90394-69f5-4237-9190-012177145e10"

// graphTenant answers what the reading calls ask of Graph: one role, one group, two
// requests and a role's settings. Anything else fails the test.
func graphTenant(t *testing.T) httpfake.Handler {
	return func(request *http.Request) httpfake.Reply {
		path := request.URL.Path
		list := func(items ...any) httpfake.Reply { return httpfake.JSON(map[string]any{"value": items}) }
		switch {
		case strings.HasSuffix(path, "/roleDefinitions"):
			return list(map[string]any{"id": globalAdmin, "displayName": "Global Administrator"})
		case strings.HasPrefix(path, "/v1.0/groups/"+pimfake.Group):
			return httpfake.JSON(map[string]any{"displayName": "Platform Admins"})
		case strings.Contains(path, "roleEligibilityScheduleInstances"):
			return list(map[string]any{"roleDefinitionId": globalAdmin, "directoryScopeId": "/", "memberType": "Direct",
				"endDateTime": "2027-01-01T00:00:00Z"})
		case strings.Contains(path, "roleAssignmentScheduleInstances"):
			return list(map[string]any{"roleDefinitionId": globalAdmin, "assignmentType": "Activated", "endDateTime": "2026-09-24T18:00:00Z"})
		case strings.Contains(path, "roleAssignmentScheduleRequests") || strings.Contains(path, "assignmentScheduleRequests"):
			return list(
				map[string]any{"id": "r1", "action": "selfActivate", "status": "PendingApproval", "roleDefinitionId": globalAdmin,
					"accessId": "member", "groupId": pimfake.Group, "createdDateTime": "2026-09-24T09:00:00Z",
					"justification": "change 7", "scheduleInfo": map[string]any{"expiration": map[string]any{"duration": "PT2H"}},
					"ticketInfo": map[string]any{"ticketNumber": "CHG7"}},
				map[string]any{"id": "r0", "action": "selfActivate", "status": "Provisioned", "roleDefinitionId": globalAdmin,
					"createdDateTime": "2026-09-20T09:00:00Z"})
		case strings.Contains(path, "eligibilityScheduleInstances") || strings.Contains(path, "assignmentScheduleInstances"):
			return list(map[string]any{"accessId": "owner", "groupId": pimfake.Group, "memberType": "Direct"})
		case path == "/v1.0/policies/roleManagementPolicyAssignments":
			return list(map[string]any{"policy": map[string]any{"rules": pimfake.Rules()}})
		}
		t.Errorf("unexpected %s", request.URL)
		return httpfake.Status(404, nil)
	}
}

// graphOn is the Graph client on a handler, and every request it sends.
func graphOn(t *testing.T, handler httpfake.Handler) (*GraphClient, *httpfake.Transport) {
	t.Helper()
	built, transport := api(t, handler)
	client, err := NewGraph(built)
	if err != nil {
		t.Fatal(err)
	}
	return client, transport
}

// asked is the first request seen whose path holds part.
func asked(t *testing.T, transport *httpfake.Transport, part string) httpfake.Seen {
	t.Helper()
	for _, seen := range transport.Seen() {
		if strings.Contains(seen.URL.Path, part) {
			return seen
		}
	}
	t.Fatalf("nothing was asked of %s", part)
	return httpfake.Seen{}
}

func TestMyEntraRolesUseFilterByCurrentUserAndNameTheRoleOnce(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	ctx := context.Background()
	eligible, err := client.RoleEligible(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	active, err := client.RoleActive(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if eligible[0].Role != "Global Administrator" || eligible[0].Ends.IsZero() || !active[0].Activated() {
		t.Fatalf("eligible %+v, active %+v", eligible, active)
	}
	seen := transport.Seen()
	if !strings.HasSuffix(seen[0].URL.Path, "/roleEligibilityScheduleInstances/filterByCurrentUser(on='principal')") {
		t.Fatalf("first asked %s", seen[0].URL.Path)
	}
	named := 0
	for _, request := range seen {
		if strings.HasSuffix(request.URL.Path, "/roleDefinitions") {
			named++
		}
	}
	if named != 1 {
		t.Fatalf("the roles' names were read %d times", named)
	}
}

func TestSomeoneElsesEntraRolesUseAPrincipalFilter(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	if _, err := client.RoleEligible(context.Background(), pimfake.Me); err != nil {
		t.Fatal(err)
	}
	request := asked(t, transport, "roleEligibilityScheduleInstances")
	if filter := request.URL.Query().Get("$filter"); filter != "principalId eq '"+pimfake.Me+"'" {
		t.Fatalf("filter %q", filter)
	}
}

func TestEntraRequestsWaitingOnMeUseTheApproverFilterNewestFirst(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	found, err := client.RoleRequests(context.Background(), true, "")
	if err != nil || len(found) != 2 || found[0].ID != "r1" || found[1].ID != "r0" {
		t.Fatalf("found %+v, error %v", found, err)
	}
	if !found[0].Pending() || found[0].Duration != "PT2H" || found[0].Ticket != "CHG7" {
		t.Fatalf("found %+v", found[0])
	}
	asked(t, transport, "filterByCurrentUser(on='approver')")
}

func TestEntraSettingsResolveTheRoleByNameAndExpandTheRules(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	found, err := client.RoleSettings(context.Background(), "global administrator")
	if err != nil || found.Role != "Global Administrator" || found.EligibleExpiry != "permanent allowed" || found.ActiveExpiry != "P180D" {
		t.Fatalf("found %+v, error %v", found, err)
	}
	policy := asked(t, transport, "roleManagementPolicyAssignments").URL.Query()
	if !strings.Contains(policy.Get("$filter"), "roleDefinitionId eq '"+globalAdmin+"'") || policy.Get("$expand") != "policy($expand=rules)" {
		t.Fatalf("asked with %v", policy)
	}
	if _, err := client.RoleSettings(context.Background(), "Chief Unicorn Officer"); !errs.Is(err, errs.NotFound) {
		t.Fatalf("error %v, want not found", err)
	}
}

func TestGroupAssignmentsNameTheGroupAndCacheIt(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	ctx := context.Background()
	eligible, err := client.GroupEligible(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	active, err := client.GroupActive(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if eligible[0].Role != "owner" || eligible[0].Scope != "Platform Admins" || active[0].Scope != "Platform Admins" {
		t.Fatalf("eligible %+v, active %+v", eligible, active)
	}
	named := 0
	for _, request := range transport.Seen() {
		if strings.Contains(request.URL.Path, "/v1.0/groups/"+pimfake.Group) {
			named++
		}
	}
	if named != 1 {
		t.Fatalf("the group's name was read %d times", named)
	}
}

func TestGroupRequestsShowTheAccessAndTheGroup(t *testing.T) {
	client, _ := graphOn(t, graphTenant(t))
	found, err := client.GroupRequests(context.Background(), false, "")
	if err != nil || found[0].Role != "member" || found[0].Scope != "Platform Admins" {
		t.Fatalf("found %+v, error %v", found, err)
	}
}

func TestGroupSettingsAskForMembersOrOwners(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	found, err := client.GroupSettings(context.Background(), pimfake.Group, "owner")
	if err != nil || found.Area != "groups" || found.Role != "owner" || found.Scope != "Platform Admins" {
		t.Fatalf("found %+v, error %v", found, err)
	}
	filter := asked(t, transport, "roleManagementPolicyAssignments").URL.Query().Get("$filter")
	if filter != "scopeId eq '"+pimfake.Group+"' and scopeType eq 'Group' and roleDefinitionId eq 'owner'" {
		t.Fatalf("filter %q", filter)
	}
}

func TestAGroupNameThatCannotBeReadFallsBackToItsID(t *testing.T) {
	tenant := graphTenant(t)
	client, _ := graphOn(t, func(request *http.Request) httpfake.Reply {
		if strings.Contains(request.URL.Path, "/v1.0/groups/") {
			return httpfake.Status(403, map[string]any{"error": map[string]any{"code": "Forbidden"}})
		}
		return tenant(request)
	})
	found, err := client.GroupEligible(context.Background(), "")
	if err != nil || found[0].Scope != pimfake.Group {
		t.Fatalf("found %+v, error %v", found, err)
	}
}

func TestARequestWithoutAGroupNeverCallsTheGroupsCollection(t *testing.T) {
	client, transport := graphOn(t, graphTenant(t))
	if _, err := client.GroupRequests(context.Background(), false, ""); err != nil {
		t.Fatal(err)
	}
	for _, request := range transport.Seen() {
		if request.URL.Path == "/v1.0/groups/" {
			t.Fatal("the groups collection was asked for a group with no id")
		}
	}
}

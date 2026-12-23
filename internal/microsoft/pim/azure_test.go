package pim

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/util"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/httpfake"
	"github.com/libre-devops/ldo-go-cli/internal/fakes/pimfake"
)

// Activating and deactivating an Azure role, through Resource Manager.

var change12 = Asked{Reason: "Change 12"}

// ownerPlan is the plan for asked of the Owner role at the fake's subscription.
func ownerPlan(t *testing.T, client *AzureClient, asked Asked) Plan {
	t.Helper()
	found, err := client.Standings(context.Background(), []string{"Owner"}, pimfake.Scope, !asked.Deactivate)
	if err != nil {
		t.Fatal(err)
	}
	planned, err := PlanChange(found[0], asked, pimfake.Me, pimfake.Now)
	if err != nil {
		t.Fatal(err)
	}
	return planned
}

func TestAzureRolesAreReadOnceAndARoleNamedTwiceIsGivenOnce(t *testing.T) {
	reader := otherDefinition("acdd72a7")
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole(), pimfake.AzureRoleAt("Reader", pimfake.Scope, reader)))
	found, err := client.Standings(context.Background(), []string{"Owner", " reader ", "OWNER"}, pimfake.Scope+"/", true)
	if err != nil {
		t.Fatal(err)
	}
	var named [][3]string
	for _, one := range found {
		named = append(named, [3]string{one.Role, one.RoleID, one.Place})
		if one.Settings == nil {
			t.Fatalf("%s has no settings read", one.Role)
		}
	}
	equal(t, named, [][3]string{{"Owner", pimfake.Owner, pimfake.Scope}, {"Reader", reader, pimfake.Scope}})
	// Each role's settings are read once, however often it is named.
	if policies := reads(tenant, "roleManagementPolicyAssignments"); len(policies) != 2 {
		t.Fatalf("settings were read %d times", len(policies))
	}
	var lists []string
	for _, path := range tenant.Read() {
		if strings.HasPrefix(path, "/providers/") {
			lists = append(lists, path[strings.LastIndex(path, "/")+1:])
		}
	}
	slices.Sort(lists)
	equal(t, lists, []string{"roleAssignmentScheduleInstances", "roleAssignmentScheduleRequests", "roleEligibilityScheduleInstances"})
	if len(tenant.Sent()) != 0 {
		t.Fatalf("sent %v", tenant.Sent())
	}
}

func TestAnAzureRoleThatWouldNotBeActivatedHasNoSettingsRead(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()),
		listed("active_azure", pimfake.Activated(pimfake.AzureRole())))
	found, err := client.Standings(context.Background(), []string{"Owner"}, pimfake.Scope, true)
	if err != nil || found[0].Settings != nil {
		t.Fatalf("stands %+v, error %v", found, err)
	}
	if policies := reads(tenant, "roleManagementPolicyAssignments"); len(policies) != 0 {
		t.Fatalf("settings were read: %v", policies)
	}
}

func TestDeactivatingAnAzureRoleReadsNeitherRequestsNorSettings(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()),
		listed("requests_azure", pimfake.AskedFor(pimfake.AzureRole())))
	found, err := client.Standings(context.Background(), []string{"Owner"}, pimfake.Scope, false)
	if err != nil || found[0].Waiting != nil || found[0].Settings != nil {
		t.Fatalf("stands %+v, error %v", found, err)
	}
	if len(reads(tenant, "Requests")) != 0 || len(reads(tenant, "Policy")) != 0 {
		t.Fatalf("read %v", tenant.Read())
	}
}

func TestAnAzureRoleJustGivenBackIsNeitherHeldNorActivatedAgainYet(t *testing.T) {
	for _, activating := range []bool{true, false} {
		left, requests := pimfake.GivenBack(pimfake.AzureRole())
		_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()),
			listed("active_azure", left), listed("requests_azure", requests...))
		found, err := client.Standings(context.Background(), []string{"Owner"}, pimfake.Scope, activating)
		if err != nil || found[0].Active != nil || found[0].Settings != nil {
			t.Fatalf("activating %t: stands %+v, error %v", activating, found, err)
		}
		asked, problem := Asked{Deactivate: true}, ""
		if activating {
			asked, problem = change12, "deactivated too recently to be activated again"
		}
		planned, err := PlanChange(found[0], asked, pimfake.Me, pimfake.Now)
		if err != nil || planned.Problem != problem || len(planned.Changes) != 0 {
			t.Fatalf("activating %t: planned %+v, error %v", activating, planned, err)
		}
		if read := reads(tenant, "Requests"); len(read) != 1 {
			t.Fatalf("activating %t: the requests were read %d times", activating, len(read))
		}
	}
}

func TestARoleAssignedOutrightElsewhereCostsADeactivationNoMoreReading(t *testing.T) {
	left, _ := pimfake.GivenBack(pimfake.AzureRoleAt("Owner", pimfake.OtherScope, pimfake.Owner))
	_, client, tenant := pimClients(t, listed("active_azure", pimfake.Activated(pimfake.AzureRole()), left))
	found, err := client.Standings(context.Background(), []string{"Owner"}, pimfake.Scope, false)
	if err != nil || found[0].Active == nil || len(reads(tenant, "Requests")) != 0 {
		t.Fatalf("stands %+v, error %v, read %v", found, err, tenant.Read())
	}
}

func TestAScopeThatIsNotOneIsRefusedBeforeAnythingIsRead(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()))
	_, err := client.Standings(context.Background(), []string{"Owner"}, "sub-platform-dev", true)
	if errs.As(err) == nil || !strings.Contains(err.Error(), "not an Azure scope") {
		t.Fatalf("error %v", err)
	}
	if len(tenant.Read()) != 0 {
		t.Fatalf("read %v", tenant.Read())
	}
}

func TestAnAzureRequestIsPutOnceUnderANameMadeForIt(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()))
	planned := ownerPlan(t, client, change12)
	tenant.Answers = []any{"PendingApproval", "Provisioned"}
	ctx := context.Background()
	if status, err := client.Change(ctx, planned); err != nil || status != "PendingApproval" {
		t.Fatalf("status %q, error %v", status, err)
	}
	if status, err := client.Change(ctx, planned); err != nil || status != "Provisioned" {
		t.Fatalf("status %q, error %v", status, err)
	}
	sent := tenant.Sent()
	if len(sent) != 2 {
		t.Fatalf("sent %d times", len(sent))
	}
	prefix := pimfake.Scope + "/providers/Microsoft.Authorization/roleAssignmentScheduleRequests/"
	name, under := strings.CutPrefix(sent[0].Path, prefix)
	if sent[0].Method != "PUT" || !under || !util.IsGUID(name) {
		t.Fatalf("sent %s %s", sent[0].Method, sent[0].Path)
	}
	// A version 4 UUID, as the reference's example names its request.
	if name[14] != '4' || !strings.ContainsRune("89ab", rune(name[19])) {
		t.Fatalf("%s is not a random UUID", name)
	}
	equal(t, sent[0].Body, planned.Body)
	if sent[0].Path == sent[1].Path {
		t.Fatalf("both requests were put to %s", sent[0].Path)
	}
}

func TestAnAzureRequestNamesTheAPIVersion(t *testing.T) {
	on := pimOn(t, listed("eligible_azure", pimfake.AzureRole()))
	planned := ownerPlan(t, on.azure, change12)
	if _, err := on.azure.Change(context.Background(), planned); err != nil {
		t.Fatal(err)
	}
	seen := on.transport.Seen()
	equal(t, seen[len(seen)-1].URL.Query(), url.Values{"api-version": {"2020-10-01"}})
}

func TestAnAzureRequestThatMayHaveBeenTakenIsNotSentAgain(t *testing.T) {
	failures := map[string]httpfake.Reply{
		"500":     httpfake.Status(500, map[string]any{}),
		"timeout": {Err: timedOut{}},
	}
	for name, failure := range failures {
		t.Run(name, func(t *testing.T) {
			_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()),
				listed("active_azure", pimfake.Activated(pimfake.AzureRole())))
			planned := ownerPlan(t, client, off)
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

func TestAnAzureRefusalSaysWhatToDoWhenTheServiceSaysWhy(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()),
		listed("active_azure", pimfake.Activated(pimfake.AzureRole())))
	planned := ownerPlan(t, client, off)
	tenant.Answers = []any{httpfake.GraphError(400, "ActiveDurationTooShort", "The minimum is 5 minutes")}
	_, err := client.Change(context.Background(), planned)
	if !errs.Is(err, errs.API) || !strings.Contains(errs.HintOf(err), "first five minutes") {
		t.Fatalf("error %v, hint %q", err, errs.HintOf(err))
	}
}

func TestAScopeThatCameBackAsSomethingElseIsNeverPutTo(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()))
	planned := ownerPlan(t, client, change12)
	planned.Standing.Place = "https://example.com/x?y"
	_, err := client.Change(context.Background(), planned)
	if errs.As(err) == nil || !strings.Contains(err.Error(), "not an Azure scope") {
		t.Fatalf("error %v", err)
	}
	if len(tenant.Sent()) != 0 {
		t.Fatalf("sent %v", tenant.Sent())
	}
}

func TestAGraphPlanIsNotSentThroughResourceManager(t *testing.T) {
	_, client, tenant := pimClients(t, listed("eligible_azure", pimfake.AzureRole()))
	planned := ownerPlan(t, client, change12)
	for _, area := range []string{"entra", "groups"} {
		planned.Standing.Area = area
		_, err := client.Change(context.Background(), planned)
		if err == nil || errs.As(err) != nil || !strings.Contains(err.Error(), "only an Azure role") {
			t.Fatalf("%s: error %v", area, err)
		}
	}
	if len(tenant.Sent()) != 0 {
		t.Fatalf("sent %v", tenant.Sent())
	}
}

// Reading Azure roles: the Python's cases, one for one.

// armInstance is a role at the fake's subscription, as Resource Manager lists it among
// someone's.
func armInstance(role string, more pimfake.Fields) map[string]any {
	properties := map[string]any{
		"scope": pimfake.Scope, "principalId": pimfake.Me, "memberType": "Direct", "assignmentType": "",
		"startDateTime": "2026-09-01T00:00:00Z", "endDateTime": nil,
		"expandedProperties": map[string]any{
			"principal":      map[string]any{"displayName": "Ana"},
			"roleDefinition": map[string]any{"displayName": role},
			"scope":          map[string]any{"displayName": "sub-platform-dev"},
		},
	}
	for name, value := range more {
		properties[name] = value
	}
	return map[string]any{"id": "/providers/Microsoft.Authorization/x/" + role, "properties": properties}
}

// azureOn is the Azure client on a handler, and every request it sends.
func azureOn(t *testing.T, handler httpfake.Handler) (*AzureClient, *httpfake.Transport) {
	t.Helper()
	built, transport := api(t, handler)
	client, err := NewAzure(built)
	if err != nil {
		t.Fatal(err)
	}
	return client, transport
}

// lists is a handler that lists items, whatever is asked.
func lists(items ...any) httpfake.Handler {
	listed := append([]any{}, items...)
	return func(*http.Request) httpfake.Reply { return httpfake.JSON(map[string]any{"value": listed}) }
}

// filters are the $filter of each request seen.
func filters(transport *httpfake.Transport) []string {
	found := []string{}
	for _, seen := range transport.Seen() {
		found = append(found, seen.URL.Query().Get("$filter"))
	}
	return found
}

func TestMyAzureEligibilityIsAskedOnceAtTheRootAsTarget(t *testing.T) {
	client, transport := azureOn(t, lists(armInstance("Owner", pimfake.Fields{"memberType": "Group"})))
	found, err := client.Eligible(context.Background(), "", nil)
	if err != nil || len(found) != 1 {
		t.Fatalf("found %+v, error %v", found, err)
	}
	if got := [3]string{found[0].Role, found[0].Scope, found[0].MemberType}; got != [3]string{"Owner", "sub-platform-dev", "Group"} {
		t.Fatalf("found %v", got)
	}
	request := transport.Seen()[0]
	if request.URL.Path != "/providers/Microsoft.Authorization/roleEligibilityScheduleInstances" {
		t.Fatalf("asked at %s", request.URL.Path)
	}
	equal(t, request.URL.Query(), url.Values{"api-version": {"2020-10-01"}, "$filter": {"asTarget()"}})
}

func TestSomeoneElsesAzureRolesAreSearchedPerScopeAndDeduplicated(t *testing.T) {
	client, transport := azureOn(t, lists(armInstance("Reader", pimfake.Fields{"assignmentType": "Assigned"})))
	other := "/subscriptions/99999999-9999-9999-9999-999999999999"
	found, err := client.Active(context.Background(), pimfake.Me, []string{pimfake.Scope, other})
	if err != nil || len(found) != 1 || !found[0].Permanent() || found[0].Activated() {
		t.Fatalf("found %+v, error %v", found, err)
	}
	equal(t, filters(transport), []string{"assignedTo('" + pimfake.Me + "')", "assignedTo('" + pimfake.Me + "')"})
	if path := transport.Seen()[1].URL.Path; !strings.HasPrefix(path, other) {
		t.Fatalf("the second search was at %s", path)
	}
}

func TestAManagementGroupIsAScopeToSearch(t *testing.T) {
	client, transport := azureOn(t, lists())
	group := "/providers/Microsoft.Management/managementGroups/mg-corp"
	if _, err := client.Eligible(context.Background(), pimfake.Me, []string{strings.TrimLeft(group, "/")}); err != nil {
		t.Fatal(err)
	}
	if path := transport.Seen()[0].URL.Path; !strings.HasPrefix(path, group+"/providers/") {
		t.Fatalf("searched at %s", path)
	}
}

func TestANamedPrincipalNeedsARealIDAndAScope(t *testing.T) {
	client, transport := azureOn(t, lists())
	cases := []struct {
		principal string
		scopes    []string
		message   string
	}{
		{"ana@corp.example", []string{pimfake.Scope}, "not an object id"},
		{pimfake.Me, []string{"../../evil"}, "not an Azure scope"},
		{pimfake.Me, []string{pimfake.Scope + "/resourceGroups/../x"}, "not an Azure scope"},
		{pimfake.Me, []string{"/providers/Microsoft.Web/sites/app1"}, "not an Azure scope"},
		{pimfake.Me, nil, "at least one scope"},
	}
	for _, test := range cases {
		_, err := client.Eligible(context.Background(), test.principal, test.scopes)
		if errs.As(err) == nil || !strings.Contains(err.Error(), test.message) {
			t.Fatalf("%s at %v: error %v, want one saying %q", test.principal, test.scopes, err, test.message)
		}
	}
	if seen := transport.Seen(); len(seen) != 0 {
		t.Fatalf("%d requests were sent", len(seen))
	}
}

func TestAzureRequestsUseTargetOrApproverFilters(t *testing.T) {
	client, transport := azureOn(t, lists(map[string]any{"id": "r1", "properties": map[string]any{
		"requestType": "SelfActivate", "status": "PendingApproval", "principalId": pimfake.Me,
		"justification": "incident 42", "createdOn": "2026-09-24T10:00:00Z",
		"scheduleInfo":       map[string]any{"expiration": map[string]any{"type": "AfterDuration", "duration": "PT4H"}},
		"expandedProperties": map[string]any{"roleDefinition": map[string]any{"displayName": "Owner"}},
	}}))
	mine, err := client.Requests(context.Background(), false, "", nil)
	if err != nil || len(mine) != 1 || !mine[0].Pending() {
		t.Fatalf("found %+v, error %v", mine, err)
	}
	if got := [3]string{mine[0].Action, mine[0].Duration, mine[0].Role}; got != [3]string{"SelfActivate", "PT4H", "Owner"} {
		t.Fatalf("found %v", got)
	}
	if _, err := client.Requests(context.Background(), true, "", nil); err != nil {
		t.Fatal(err)
	}
	equal(t, filters(transport), []string{"asTarget()", "asApprover()"})
}

func TestAzureSettingsFindTheRoleThenReadItsEffectiveRules(t *testing.T) {
	client, _ := azureOn(t, func(request *http.Request) httpfake.Reply {
		if strings.HasSuffix(request.URL.Path, "/roleDefinitions") {
			if filter := request.URL.Query().Get("$filter"); filter != "roleName eq 'Owner'" {
				t.Errorf("the role was looked for with %q", filter)
			}
			return httpfake.JSON(map[string]any{"value": []any{
				map[string]any{"id": pimfake.Scope + "/providers/Microsoft.Authorization/roleDefinitions/o"}}})
		}
		return httpfake.JSON(map[string]any{"value": []any{map[string]any{"properties": map[string]any{"effectiveRules": pimfake.Rules()}}}})
	})
	found, err := client.Settings(context.Background(), "Owner", pimfake.Scope)
	if err != nil || found.MaxActivation != "PT8H" || !found.RequiresMFA || !found.RequiresApproval {
		t.Fatalf("found %+v, error %v", found, err)
	}
	equal(t, found.Approvers, []string{"Security Leads"})
}

func TestAzureSettingsForAnUnknownRoleSaySo(t *testing.T) {
	client, _ := azureOn(t, lists())
	_, err := client.Settings(context.Background(), "Nope", pimfake.Scope)
	refused(t, err, errs.NotFound, "no Azure role is named")
}
